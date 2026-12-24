import { expect, type Page, test } from "@playwright/test"

import { openRouter } from "./openrouter"

const words = "The rain has not stopped since morning.\nStay as long as you like."

test("the letter waits for a model, comes back when it was not read, and is answered", async ({
  page,
  browser,
}) => {
  const provider = await openRouter()
  await page.goto("/")

  const name = page.getByLabel("Its name")
  await expect(name).toBeFocused()
  await page.getByRole("button", { name: "Send" }).click()
  await expect(name).toBeFocused()
  await expect(name).toHaveAttribute("aria-invalid", "true")
  await name.fill("Ferney")
  await expect(name).not.toHaveAttribute("aria-invalid")
  // Nor is anybody met without a letter.
  const letter = page.getByRole("textbox", { name: "Letter" })
  await page.getByRole("button", { name: "Send" }).click()
  await expect(letter).toBeFocused()
  await expect(letter).toHaveAttribute("aria-invalid", "true")
  await letter.fill(words)
  await expect(letter).not.toHaveAttribute("aria-invalid")
  await page.getByLabel("Your name").fill("Wren")
  await page.getByLabel("Where you write from").fill("Harbour Street")
  await page.getByRole("button", { name: "Say who it is" }).click()
  const about = page.getByLabel("Who Ferney is")
  await about.fill("Keeps the lighthouse.")

  // It gets one unless told otherwise: containers.spec.ts goes on with it.
  const machine = page.getByRole("switch", { name: "Give it a machine of its own" })
  await expect(machine).toBeChecked()

  // Nobody can read it yet.
  await page.getByRole("button", { name: "Send" }).click()
  await expect(page.getByText("Connect a model first")).toBeVisible()
  await page.getByRole("button", { name: "API key" }).click()
  await page.getByLabel("API key").fill("sk-or-v1-test")
  await expect(page.getByRole("button", { name: "OpenRouter" })).toHaveAttribute(
    "aria-pressed",
    "true",
  )
  await page.getByRole("button", { name: "Use another address" }).click()
  await page.getByLabel("API address").fill(provider.url)

  // It goes by itself then, and comes back.
  provider.will({ status: 402, message: "Insufficient credits" })
  await page.getByRole("button", { name: "Connect", exact: true }).click()
  await expect(page.getByText("The letter did not arrive")).toBeVisible()
  await expect(page.getByText("The quota at OpenRouter is used up.")).toBeVisible()
  await expect(page.getByText("Insufficient credits")).toBeVisible()
  await expect(letter).toHaveValue(words)

  // Another browser has no draft of it, and shows it all the same.
  const elsewhere = await browser.newContext({
    baseURL: new URL(page.url()).origin,
    storageState: { cookies: (await page.context().storageState()).cookies, origins: [] },
  })
  const other = await elsewhere.newPage()
  // Its machine is made meanwhile. That changes the computer's networks, and a
  // browser that opens a page just then gives up and has to be asked again.
  await expect(async () => {
    await other.goto("/")
    await expect(other.getByLabel("Its name")).toHaveValue("Ferney", { timeout: 2_000 })
  }).toPass()
  await expect(other.getByRole("textbox", { name: "Letter" })).toHaveValue(words)
  await expect(other.getByLabel("Who Ferney is")).toHaveValue("Keeps the lighthouse.")
  await expect(other.getByRole("switch")).toBeChecked()

  const both = (look: (p: Page) => Promise<void>) => Promise.all([look(page), look(other)])
  const read = Promise.withResolvers<void>()
  provider.will({
    calls: [
      ["choose_color", { hue: 150 }],
      ["say", { text: "I am Ferney, then.\n\nThank you for the rain." }],
    ],
    after: read.promise,
  })
  await letter.fill(`${words} F.`)
  await page.getByRole("button", { name: "Try again" }).click()
  await both(async (p) => {
    await expect(p.getByText("Reading your letter")).toBeVisible()
    await expect(p.getByText("Stay as long as you like. F.")).toBeVisible()
    await expect(p.getByText("Harbour Street, ")).toBeVisible()
  })

  read.resolve()
  await both(async (p) => {
    await expect(p.getByText("Thank you for the rain.")).toBeVisible()
    await expect(p.getByText("Chose this colour for itself")).toBeVisible()
  })
  await page.reload()
  await expect(page.getByRole("heading", { name: "Ferney" })).toBeVisible()
  await expect(page.getByText("Thank you for the rain.")).toBeVisible()
  await expect(page.getByText("Chose this colour for itself")).toBeVisible()

  await page.getByRole("link", { name: "Settings" }).click()
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await expect(page.getByText("Thank you for the rain.")).toBeVisible()
  // Nothing of the letter stays behind, and the next one has an id of its own.
  const kept = await page.evaluate(() => localStorage.getItem("letterati.letters"))
  expect(JSON.parse(kept!)).toEqual({ next: expect.any(String), letters: {} })
  expect(page.url()).not.toContain(JSON.parse(kept!).next)

  await elsewhere.close()
  provider.close()
})
