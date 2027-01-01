import { expect, type Page, test } from "@playwright/test"

import { openRouter } from "./openrouter"

const words = "The rain has not stopped since morning.\nStay as long as you like."

test("what an agent needs is seen to first, and its letter comes back and is answered", async ({
  page,
  browser,
}) => {
  const provider = await openRouter()
  const before = page.getByRole("heading", { name: "Before the letter" })
  const write = (role: "button" | "link") =>
    page.getByRole(role, { name: "Write the first letter", exact: true })
  const machine = page.getByRole("region", { name: "Machine" })
  const chosen = (name: string) => machine.getByRole("button", { name, pressed: true })
  await page.goto("/")
  await expect(before).toBeVisible()
  await expect(write("button")).toBeDisabled()

  // The language can be found from any other.
  await page.getByRole("button", { name: "English" }).click()
  await page.getByRole("menuitemradio", { name: "简体中文" }).click()
  await expect(page.getByRole("heading", { name: "写信之前" })).toBeVisible()
  await page.getByRole("button", { name: "简体中文" }).click()
  await page.getByRole("menuitemradio", { name: "English" }).click()
  await expect(before).toBeVisible()

  await page.getByRole("button", { name: "API", exact: true }).click()
  await page.getByLabel("API key").fill("sk-or-v1-test")
  await expect(
    page.getByRole("button", { name: "OpenRouter", exact: true, pressed: true }),
  ).toBeVisible()
  // The page asks for no other address: that is for the settings.
  await page.route(/ModelService\/Connect$/, async (route) => {
    const data = route.request().postDataJSON() as object
    await route.continue({ postData: JSON.stringify({ ...data, baseUrl: provider.url }) })
  })
  await page.getByRole("button", { name: "Connect", exact: true }).click()
  await expect(page.getByText("OpenRouter connected")).toBeVisible()

  // It gets a machine only if it is told to. One that is not connected yet is waited for.
  await expect(chosen("None for now")).toBeVisible()
  await expect(write("link")).toBeVisible()
  await machine.getByRole("button", { name: "SSH" }).click()
  await expect(write("button")).toBeDisabled()
  // containers.spec.ts goes on with this one.
  await machine.getByRole("button", { name: "Container" }).click()
  await write("link").click()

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

  // There is a way back, which loses nothing.
  await page.getByRole("link", { name: "Back to the preparations" }).click()
  await expect(chosen("Container")).toBeVisible()
  await write("link").click()
  await expect(letter).toHaveValue(words)

  provider.will({ status: 402, message: "Insufficient credits" })
  await page.getByRole("button", { name: "Send" }).click()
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

  const both = (look: (p: Page) => Promise<void>) => Promise.all([look(page), look(other)])
  const read = Promise.withResolvers<void>()
  provider.will({
    calls: [
      ["change_self", { hue: 150 }],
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
