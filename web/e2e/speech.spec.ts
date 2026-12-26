import { readFileSync } from "node:fs"

import { devices, expect, type Locator, type Page, test } from "@playwright/test"

import { administer, modelsFor } from "./admin"
import { ask, ears } from "./ears"
import { connected } from "./openrouter"
import { session } from "./session"
import { telegram } from "./telegram"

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

test("the user chooses who turns recordings into words", async ({ page }) => {
  const provider = await connected(page)
  await chat(page, "Ferney")
  await expect(button(page, "Add files")).toBeVisible()
  await expect(button(page, "Speak")).toHaveCount(0)
  await page.goto("/admin/models")
  await expect(page.getByText(/^No connected provider can do this/)).toBeVisible()

  const service = await ears()
  await ask(page, "Connect", { provider: "openai", key: "sk-test", baseUrl: service.url })
  await page.reload()
  const { rows, add, press } = modelsFor(page, "Voice to text")
  await expect(rows).toHaveText([/^gpt-transcribeOpenAI/])
  await expect(page.getByText(/^Each recording is sent to the first model/)).toBeVisible()
  await press("Remove gpt-transcribe").click()
  await expect(page.getByText(/^Not in use\. Voice messages stay files/)).toBeVisible()
  await chat(page, "Ferney")
  await expect(button(page, "Add files")).toBeVisible()
  await expect(button(page, "Speak")).toHaveCount(0)

  // One of the user's own is tried, and may be called anything.
  await page.goto("/admin/models")
  await ask(page, "ConnectCompatible", { name: "My ears", baseUrl: service.url })
  await page.reload()
  await add("whisper-1")
  expect(service.asked).toHaveLength(1)
  await add("gpt-transcribe")
  await expect(rows).toHaveText([/whisper-1My ears/, /gpt-transcribeOpenAI/])
  await page.goto("/admin/providers")
  const own = page.getByRole("group", { name: "My ears" })
  await expect(own.getByText("Used for: Voice to text")).toBeVisible()
  await own.getByRole("button", { name: "Disconnect" }).click()
  await expect(
    own.getByText("Its models are taken out of these lists: Voice to text."),
  ).toBeVisible()
  await own.getByRole("button", { name: "Disconnect My ears" }).click()
  await expect(own).toHaveCount(0)
  await page.goto("/admin/models")
  await expect(rows).toHaveText([/gpt-transcribeOpenAI/])
  await ask(page, "Disconnect", { provider: "openai" })
  service.close()
  provider.close()
})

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

test("the next one is asked when the first does not do it", async ({ page }) => {
  const { service, close } = await begun(page)
  const other = await ears()
  await ask(page, "ConnectCompatible", { name: "My ears", baseUrl: other.url })
  await page.goto("/admin/models")
  const { rows, add } = modelsFor(page, "Voice to text")
  await expect(rows).toHaveText([/gpt-transcribe/])
  await add("whisper-1")
  await chat(page, "Ferney")
  service.will({ status: 401, message: "This key was revoked" })
  other.will({ words: "The other one hears." })
  await speak(page)
  await expect(box(page)).toHaveValue("The other one hears.")
  await expect(page.getByRole("alert")).toHaveCount(0)
  expect(service.asked).toHaveLength(1)
  expect(other.asked).toHaveLength(2) // the first was a second of silence, to try it
  await box(page).fill("")

  await page.goto("/admin/providers")
  const own = page.getByRole("group", { name: "My ears" })
  await own.getByRole("button", { name: "Disconnect" }).click()
  await own.getByRole("button", { name: "Disconnect My ears" }).click()
  await expect(own).toHaveCount(0)
  await close()
})

test("a recording ends by itself after five minutes", async ({ page }) => {
  const { service, close } = await begun(page)
  await page.clock.install()
  await button(page, "Speak").click()
  await expect(button(page, "Finish")).toBeVisible()
  await page.clock.fastForward("04:59")
  await expect(page.getByRole("timer")).toHaveText("4:59")
  expect(service.asked).toEqual([])
  await page.clock.fastForward("00:02")
  await expect(box(page)).toHaveValue("It rains.")
  await box(page).fill("")
  await close()
})

test("why the browser does not record", async ({ page, playwright, baseURL }) => {
  const { close } = await begun(page)
  const strict = await playwright.chromium.launch({
    args: ["--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream=deny"],
  })
  const other = await strict.newPage({ baseURL, storageState: session, reducedMotion: "reduce" })
  await chat(other, "Ferney")
  await button(other, "Speak").click()
  await expect(other.getByRole("alert")).toContainText("Allow it in the site settings")
  await strict.close()

  await page.addInitScript(() => Object.defineProperty(window, "isSecureContext", { value: false }))
  await chat(page, "Ferney")
  await button(page, "Speak").click()
  await expect(page.getByRole("alert")).toContainText("an address that begins with https://")
  await close()
})

test("a voice message can be heard again, with its words below", async ({ page }) => {
  const { provider, service, close } = await begun(page)
  // Not the bot of the other tests, whose messages are numbered as these are.
  const token = "234567:made-up-for-this-test"
  const there = await telegram(token, {
    id: 234567,
    name: "Voltaire’s bot",
    user: "voltaire_test_bot",
  })
  await administer(page, "Voltaire")
  await page.getByRole("link", { name: "Messaging" }).click()
  const part = page.getByRole("region", { name: "Telegram" })
  await part.getByLabel("Token").fill(token)
  await part.getByRole("button", { name: "Connect" }).click()
  await part.getByRole("button", { name: "Make a link" }).click()
  const link = part.getByRole("link", { name: "Open in Telegram" })
  const code = new URL((await link.getAttribute("href"))!).searchParams.get("start")
  there.write(`/start ${code}`)
  await expect(part.getByText("Kim (@kim_7)")).toBeVisible()
  await chat(page, "Voltaire")

  const voice = readFileSync("e2e/voice.ogg")
  service.will({ words: "The lake is as smooth as glass." })
  provider.will({ calls: [["say", { text: "Then row across." }]] })
  there.write("", undefined, voice)
  const heard = said(page, "The lake is as smooth as glass.")
  await expect(heard).toBeVisible()
  await expect(said(page, "Then row across.")).toBeVisible({ timeout: 15_000 })
  expect(provider.shown()).toContain("Voice message, transcribed; some words may be misheard")
  const player = heard.getByRole("group", { name: "Voice message" })
  await expect(player).toContainText("0:00 / 0:04")
  const above = (await player.boundingBox())!
  const words = (await heard.getByText("The lake is as smooth as glass.").boundingBox())!
  expect(above.y + above.height).toBeLessThanOrEqual(words.y)
  await player.getByRole("button", { name: "Play" }).click()
  await expect(player.getByRole("button", { name: "Pause" })).toBeVisible()
  await expect(player).toContainText("0:01 / 0:04")
  await player.getByRole("button", { name: "Pause" }).click()
  const place = player.getByRole("slider", { name: "Position" })
  await place.focus()
  await page.keyboard.press("End")
  await expect(player).toContainText("0:04 / 0:04")
  await page.keyboard.press("Home")
  await player.getByRole("button", { name: "Play" }).click()
  // At its end it is ready to begin again.
  await expect(player.getByRole("button", { name: "Play" })).toBeVisible()
  await expect(player).toContainText("0:00 / 0:04")

  service.will({ status: 401, message: "This key was revoked" })
  provider.will({ calls: [["say", { text: "I could not hear that." }]] })
  there.write("From the shore.", undefined, voice)
  const unheard = said(page, "From the shore.")
  await expect(unheard).toContainText("It could not be transcribed")
  await expect(unheard.getByRole("button", { name: "Play" })).toBeVisible()
  await expect(said(page, "I could not hear that.")).toBeVisible({ timeout: 15_000 })
  expect(provider.shown()).toContain("not transcribed: the service refused the key")

  await administer(page, "Voltaire")
  await page.getByRole("link", { name: "Messaging" }).click()
  await part.getByRole("button", { name: "Disconnect" }).click()
  await part.getByRole("button", { name: "Disconnect Telegram" }).click()
  await expect(part.getByText("Make a bot")).toBeVisible()
  there.close()
  await close()
})

/** What a finger does not find. */
const small = (within: Locator) =>
  within.evaluate((part) =>
    [...part.querySelectorAll("a, button, input:not([hidden])")]
      .filter((e) => e.getBoundingClientRect().height < 44)
      .map((e) => e.outerHTML),
  )

test("on a phone", async ({ page: other, browser, baseURL }) => {
  const { close } = await begun(other)
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const page = await phone.newPage()
  await chat(page, "Voltaire")
  expect(await small(page.locator("form"))).toEqual([])
  const player = page.getByRole("group", { name: "Voice message" }).last()
  expect(await small(player)).toEqual([])
  await button(page, "Speak").tap()
  await expect(page.getByRole("timer")).toHaveText("0:01")
  expect(await small(page.locator("form"))).toEqual([])
  const wide = await page.evaluate(
    () =>
      [...document.querySelectorAll("html, main, form p, form fieldset, article")].filter(
        (e) => e.scrollWidth > e.clientWidth,
      ).length,
  )
  expect(wide).toBe(0)
  await button(page, "Finish").tap()
  await expect(box(page)).toHaveValue("It rains.")
  // The keyboard would cover what one is to look at.
  await expect(box(page)).not.toBeFocused()
  await box(page).fill("")
  await phone.close()
  await close()
})
