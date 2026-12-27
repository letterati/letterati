import { expect, type Page, test } from "@playwright/test"

import { connected } from "./openrouter"

// Ferney is there and has been talked with. Voltaire is the second, with a
// model of his own.

const side = (page: Page) => page.getByRole("navigation", { name: "Main" })
const row = (page: Page, name: string) => side(page).getByRole("link", { name })
const box = (page: Page) => page.getByRole("textbox")
const model = (page: Page, of: string) => page.getByRole("combobox", { name: of, exact: true })

test("a second letter is written, comes back, is taken back, and wakes one agent", async ({
  page,
}) => {
  const provider = await connected(page)
  const ferney = page.url()
  await box(page).fill("I was about to say")

  await row(page, "New agent").click()
  const letter = page.getByRole("textbox", { name: "Letter" })
  await letter.fill("Is it you?")
  await page.getByLabel("Its name").fill("Voltaire")
  await expect(model(page, "Model")).toHaveValue("Default (swift-1)")
  await model(page, "Model").fill("2")
  await page.getByRole("option", { name: "swift-2" }).click()

  const machine = page.getByRole("switch", { name: "Give it a machine of its own" })
  await expect(machine).toBeChecked()
  await page.getByText("Give it a machine of its own").click()

  // Going elsewhere loses nothing, on either page.
  await row(page, "Ferney").click()
  await expect(page).toHaveURL(ferney)
  await expect(box(page)).toHaveValue("I was about to say")
  await page.goBack()
  await expect(letter).toHaveValue("Is it you?")
  const written = page.url()
  await page.reload()
  await expect(page).toHaveURL(written)
  await expect(letter).toHaveValue("Is it you?")
  await expect(model(page, "Model")).toHaveValue("swift-2")
  await expect(machine).not.toBeChecked()
  await expect(page.getByRole("button", { name: "Take the letter back" })).toBeHidden()

  provider.willAs("birds/swift-2", { status: 402, message: "Insufficient credits" })
  await page.getByRole("button", { name: "Send" }).click()
  await expect(page.getByText("The letter did not arrive")).toBeVisible()
  await expect(page.getByText("The quota at OpenRouter is used up.")).toBeVisible()
  await expect(row(page, "Voltaire").getByText("Stuck")).toBeVisible()
  await expect(page).toHaveURL(written)

  await page.getByRole("button", { name: "Take the letter back" }).click()
  await expect(row(page, "Voltaire")).toBeHidden()
  await expect(page).toHaveURL(ferney)
  await row(page, "New agent").click()
  await expect(page).not.toHaveURL(written)
  await expect(page.getByLabel("Its name")).toHaveValue("Voltaire")
  await expect(letter).toHaveValue("Is it you?")
  await expect(model(page, "Model")).toHaveValue("swift-2")

  // Pressed twice, with the first answer lost, it is still one letter.
  const read = Promise.withResolvers<void>()
  provider.willAs("birds/swift-2", {
    calls: [["say", { text: "It is I." }]],
    after: read.promise,
  })
  await page.route(/AgentService\/WriteFirstLetter$/, async (route) => {
    await route.fetch()
    await route.abort()
  })
  await page.getByRole("button", { name: "Send" }).dblclick()
  await expect(page.getByText("Reading your letter")).toBeVisible()
  await expect(row(page, "Voltaire").getByText("Working")).toBeAttached()
  read.resolve()
  await expect(page.getByText("It is I.")).toBeVisible()
  await expect(row(page, "Voltaire")).toHaveCount(1)
  await expect(row(page, "Voltaire").getByText("unread")).toHaveCount(0)
  // The next letter begins anew.
  await row(page, "New agent").click()
  await expect(page.getByLabel("Its name")).toHaveValue("")

  await page.goto("/agents/00000000-0000-4000-8000-000000000000")
  await expect(page.getByText("Nothing at this address")).toBeVisible()
  await page.getByRole("link", { name: "Go home" }).click()
  await expect(page.getByText("It is I.")).toBeVisible()
  // Whoever is there is at no page where agents speak: presence.spec.ts begins so.
  await page.goto("/admin")
  provider.close()
})
