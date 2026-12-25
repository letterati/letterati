import { expect, type Page, test } from "@playwright/test"

import { connected, type Step } from "./openrouter"

// Ferney and Voltaire are there and awake, each with a model of its own.
test.describe.configure({ mode: "serial" })

const side = (page: Page) => page.getByRole("navigation", { name: "Main" })
const row = (page: Page, name: string) => side(page).getByRole("link", { name })
const box = (page: Page) => page.getByRole("textbox")
const log = (page: Page) => page.getByRole("log")
const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true })
const say = (text: string): Step => ({ calls: [["say", { text }]] })

async function begun(page: Page) {
  const provider = await connected(page)
  await page.goto("/admin/models")
  for (const [name, model] of [
    ["Ferney", "swift-1"],
    ["Voltaire", "swift-2"],
  ] as const) {
    const choice = page.getByRole("combobox", { name, exact: true })
    // oxlint-disable no-await-in-loop -- one after the other, as anybody would
    await choice.click()
    await page.getByRole("option", { name: model, exact: true }).click()
    await expect(choice).toHaveValue(model)
    // oxlint-enable no-await-in-loop
  }
  await page.goto("/")
  await expect(row(page, "New room")).toBeVisible()
  return provider
}

async function administer(page: Page, name: string) {
  await page.goto("/admin")
  await page.getByRole("link", { name: "Agents" }).click()
  await page.getByRole("main").getByRole("link", { name }).click()
  await expect(page.getByRole("heading", { name })).toBeVisible()
}

test("an agent is called otherwise, by the user and by itself", async ({ page, context }) => {
  const provider = await begun(page)
  await row(page, "New room").click()
  await button(page, "Voltaire").click()
  await box(page).fill("Who is who?")
  provider.willAs("birds/swift-2", say("I am the second."))
  await box(page).press("Enter")
  await expect(page).toHaveURL(/\/rooms\/[0-9a-f-]{36}$/)
  const said = (by: string) => log(page).getByRole("article", { name: `Message from ${by}` })
  await expect(said("Voltaire")).toHaveText(/I am the second/, { timeout: 15_000 })
  const room = page.url()
  await page.getByRole("button", { name: /^Who is here/ }).click()
  await button(page, "Invite Ferney").click()
  await expect(button(page, "Remove Ferney")).toBeVisible()

  await administer(page, "Voltaire")
  const save = button(page, "Save")
  await expect(save).toBeDisabled()
  await expect(button(page, "All versions")).toBeHidden()
  await page.getByLabel("Its name").fill(" ")
  await expect(save).toBeDisabled()
  await page.getByLabel("Its name").fill("Candide")
  await page.getByLabel("What it calls you").fill("Wren")
  await page.getByLabel("Who it is").fill("Tends a garden.\n*Mostly.*")
  await save.click()
  await expect(page.getByRole("heading", { name: "Candide" })).toBeVisible()
  await expect(save).toBeDisabled()
  await button(page, "All versions").click()
  await page.getByRole("button", { name: "Version 2, by you" }).click()
  await expect(page.getByRole("definition").getByText("*Mostly.*")).toBeVisible()
  await page.getByRole("button", { name: "Version 1, from its first letter" }).click()
  await expect(page.getByRole("definition").getByText("Voltaire")).toBeVisible()

  // It is called so in the room as well, over what it has said before.
  const line = log(page).getByText("Voltaire is now called Candide")
  await page.goto(room)
  await expect(line).toBeVisible()
  await expect(said("Candide")).toHaveText(/I am the second/)
  await expect(button(page, "Who is here, and what about: Candide, Ferney")).toBeVisible()
  await expect(row(page, "Voltaire")).toBeHidden()
  await row(page, "Candide").click()
  await expect(line).toBeVisible()
  await expect(said("Voltaire")).toHaveCount(0)
  await expect(said("Candide")).not.toHaveCount(0)

  // It sees who it is now, and thinks otherwise while the user writes too.
  const other = await context.newPage()
  await administer(other, "Candide")
  await other.getByLabel("Its name").fill("Pangloss")
  provider.willAs(
    "birds/swift-2",
    {
      calls: [
        [
          "change_self",
          { name: "Voltaire", user_name: null, old_text: "a garden", new_text: "two gardens" },
        ],
      ],
    },
    say("I like my old name better."),
  )
  await box(page).fill("Are you content?")
  await box(page).press("Enter")
  await expect(log(page).getByText("I like my old name better.")).toBeVisible()
  expect(provider.shown()).toContain("Wren has changed this about you")
  await expect(log(page).getByText("Candide is now called Voltaire")).toBeVisible()
  await expect(row(page, "Voltaire")).toBeVisible()
  await expect(other.getByLabel("Its name")).toHaveValue("Pangloss")
  await expect(other.getByLabel("Who it is")).toHaveValue("Tends two gardens.\n*Mostly.*")
  await expect(other.getByRole("alert")).toContainText(
    "Voltaire has changed this itself meanwhile.",
  )
  await button(other, "All versions").click()
  await expect(other.getByRole("button", { name: "Version 3, by itself" })).toBeVisible()
  await other.getByLabel("Its name").fill("Voltaire")
  await expect(button(other, "Save")).toBeDisabled()
  provider.close()
})

test("one parts from one of two, and meets it again", async ({ page }) => {
  const provider = await connected(page)
  await administer(page, "Voltaire")
  await button(page, "Part for now").click()
  await button(page, "Part for now").click()
  await expect(button(page, "Meet again")).toBeVisible()
  await page.goto("/admin/agents")
  const away = page.getByRole("main").getByRole("link", { name: "Voltaire" })
  await expect(away).toContainText("Parted for now")

  // It is folded away on the side, and is still in the room.
  await page.goto("/")
  await expect(row(page, "Ferney")).toHaveAttribute("aria-current", "page")
  const fold = side(page).getByRole("button", { name: "Parted for now" })
  await expect(fold).toHaveText(/1$/)
  await expect(row(page, "Voltaire")).toHaveCount(0)
  await row(page, "Who is who?").click()
  await expect(log(page).getByText("You and Voltaire parted for now")).toBeVisible()
  await expect(box(page)).toBeVisible()
  const remains = page.getByText("You have parted for now from everybody here")
  await expect(remains).toHaveCount(0)
  await page.getByRole("button", { name: /^Who is here/ }).click()
  const dialog = page.getByRole("dialog")
  await expect(
    dialog.getByRole("listitem").filter({ hasText: "Voltaire" }).getByText("Parted for now"),
  ).toBeVisible()
  await button(page, "Remove Ferney").click()
  await button(page, "Remove Ferney").click()
  await expect(button(page, "Invite Ferney")).toBeVisible()
  await button(page, "Close").click()
  await expect(remains).toBeVisible()

  // Nobody brings it anywhere.
  await row(page, "New room").click()
  await expect(button(page, "Ferney")).toBeVisible()
  await expect(button(page, "Voltaire")).toHaveCount(0)

  await fold.click()
  await row(page, "Voltaire").click()
  await expect(log(page).getByText("I like my old name better.")).toBeVisible()
  await expect(page.getByText("You and Voltaire have parted for now, since")).toBeVisible()
  await expect(box(page)).toHaveCount(0)
  provider.willAs("birds/swift-2", say("There you are."))
  await button(page, "Meet again").click()
  await expect(log(page).getByText("There you are.")).toBeVisible()
  expect(provider.shown()).toContain("have met again. You had parted for now on")
  await expect(box(page)).toBeVisible()
  await expect(fold).toHaveCount(0)
  await row(page, "Who is who?").click()
  await expect(log(page).getByText("You and Voltaire met again")).toBeVisible()
  await expect(remains).toHaveCount(0)
  provider.close()
})
