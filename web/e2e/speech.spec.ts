import { expect, type Page, test } from "@playwright/test"

import { ask, ears } from "./ears"
import { connected } from "./openrouter"

// Ferney and Voltaire are there. There is one list of what turns recordings into words.
test.describe.configure({ mode: "serial" })

test.beforeEach(({ page }) => {
  page.on("console", (m) => {
    if (m.text().includes("Content Security Policy")) throw new Error(`console: ${m.text()}`)
  })
})

const box = (page: Page) => page.getByRole("textbox")
const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true })
const said = (page: Page, text: string) =>
  page.getByRole("log").getByRole("article").filter({ hasText: text })

async function chat(page: Page, name: string) {
  await page.goto("/")
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: new RegExp(`^${name}`) })
    .click()
  await expect(box(page)).toBeVisible()
}

/** The conversation with Ferney, and a service that hears. */
async function begun(page: Page) {
  const provider = await connected(page)
  const service = await ears()
  await ask(page, "Connect", { provider: "openai", key: "sk-test", baseUrl: service.url })
  await ask(page, "SetModels", {
    usage: "hearing",
    list: { models: [{ provider: "openai", model: "gpt-transcribe" }] },
  })
  await chat(page, "Ferney")
  await expect(button(page, "Speak")).toBeVisible()
  return {
    provider,
    service,
    async close() {
      await ask(page, "Disconnect", { provider: "openai" })
      provider.close()
      service.close()
    },
  }
}

/** Records for a moment. */
async function speak(page: Page) {
  await button(page, "Speak").click()
  await expect(page.getByRole("timer")).toHaveText("0:01")
  await button(page, "Finish").click()
}

test("what is spoken comes in at the cursor, to be looked at and sent", async ({ page }) => {
  const { provider, service, close } = await begun(page)
  await box(page).fill("Look. Good night.")
  await box(page).evaluate((field: HTMLTextAreaElement) => field.setSelectionRange(5, 5))
  const release = service.hold()
  await speak(page)
  await expect(page.getByRole("status").getByText("Turning it into words")).toBeAttached()
  release()
  await expect(box(page)).toHaveValue("Look. It rains. Good night.")
  await expect(box(page)).toBeFocused()
  await expect(page.getByRole("timer")).toHaveCount(0)
  await page.keyboard.type(" Again.")
  await expect(box(page)).toHaveValue("Look. It rains. Again. Good night.")
  expect(service.asked).toHaveLength(1)
  expect(service.asked[0]!.name).toMatch(/\.webm$/)
  expect(service.asked[0]!.size).toBeGreaterThan(1000)
  await expect(said(page, "It rains.")).toHaveCount(0)

  provider.will({ calls: [["say", { text: "Take an umbrella." }]] })
  await box(page).press("Enter")
  await expect(said(page, "Look. It rains. Again. Good night.")).toBeVisible()
  await expect(said(page, "Take an umbrella.")).toBeVisible({ timeout: 15_000 })
  await expect(page.locator("audio")).toHaveCount(0)
  await close()
})

test("a recording can be dropped, fail, and be tried again", async ({ page }) => {
  const { service, close } = await begun(page)
  await box(page).fill("Kept.")
  // With the keyboard alone.
  await button(page, "Speak").focus()
  await page.keyboard.press("Enter")
  await expect(page.getByRole("timer")).toBeVisible()
  await expect(button(page, "Finish")).toBeFocused()
  await button(page, "Drop the recording").press("Enter")
  await expect(page.getByRole("timer")).toHaveCount(0)
  await expect(box(page)).toBeFocused()
  expect(service.asked).toEqual([])

  service.will({ status: 401, message: "This key was revoked" })
  await speak(page)
  const alert = page.getByRole("alert")
  await expect(alert).toContainText("OpenAI did not accept this API key.")
  await expect(alert).toContainText("This key was revoked")
  service.will({ words: "It rains." })
  await button(page, "Try again").click()
  await expect(box(page)).toHaveValue("Kept. It rains.")
  await expect(alert).toHaveCount(0)
  expect(service.asked).toHaveLength(2)
  expect(service.asked[0]).toEqual(service.asked[1])

  service.will({ words: "" })
  await speak(page)
  await expect(alert).toHaveText("Nothing could be heard. Say it again.")
  await expect(button(page, "Try again")).toHaveCount(0)
  await button(page, "Drop the recording").click()
  await expect(alert).toHaveCount(0)

  // Whoever leaves the page takes the recording along.
  const release = service.hold()
  await speak(page)
  await expect(page.getByRole("status").getByText("Turning it into words")).toBeAttached()
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: /^Voltaire/ })
    .click()
  await expect(box(page)).toHaveValue("")
  await expect(button(page, "Speak")).toBeEnabled()
  release()
  await chat(page, "Ferney")
  await expect(box(page)).toHaveValue("Kept. It rains.")
  await box(page).fill("")
  await close()
})
