import { setTimeout } from "node:timers/promises"

import { type BrowserContext, expect, type Page, test } from "@playwright/test"

import { connected } from "./openrouter"
import { countNotes, notes } from "./sound"
import { telegram } from "./telegram"

// Ferney and Voltaire are there, and nobody is connected to Telegram. Every page
// of a test has the focus, so opening one is doing something there, unless the test
// says that the user looks elsewhere.
test.describe.configure({ mode: "serial" })

interface Report {
  pageId: string
  visible?: boolean
  uses?: string
  idleMs?: string
  messageSounds?: boolean
}

/** What the pages of a browser tell the core of themselves, the latest last. */
function reports(context: BrowserContext) {
  const all: Report[] = []
  context.on("request", (r) => {
    if (r.url().endsWith("/ReportPage")) all.push(r.postDataJSON() as Report)
  })
  return all
}

const row = (page: Page, name: string) =>
  page.getByRole("navigation", { name: "Main" }).getByRole("link", { name })
const box = (page: Page) => page.getByRole("textbox")
const said = (page: Page, text: string) =>
  page.getByRole("log").getByRole("article").filter({ hasText: text })
async function write(page: Page, text: string) {
  await box(page).fill(text)
  await box(page).press("Enter")
}

const reported = new WeakMap<BrowserContext, Report[]>()
test.beforeEach(({ context }) => {
  reported.set(context, reports(context))
})
// A browser that is closed says nothing of its pages any more. For 15 seconds the core
// would take the user to be at them in the next test, so what they would have said is
// said for them. The last page of several.spec.ts, the file before, is of the
// administration, where nobody counts as being there.
test.afterEach(async ({ context, request, baseURL }) => {
  await Promise.all(context.pages().map((page) => page.close()))
  const pages = new Set(reported.get(context)!.map((r) => r.pageId))
  await Promise.all(
    [...pages].map(async (pageId) => {
      const res = await request.post("/rpc/letterati.v1.SystemService/ReportPage", {
        data: { pageId, number: 1_000_000 },
        headers: { origin: baseURL! },
      })
      expect(res.status(), await res.text()).toBe(200)
    }),
  )
})

test("a page tells when it is used, and not that it is open", async ({ page, context }) => {
  const told = reported.get(context)!
  await page.clock.install()
  await page.goto("/settings")
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible()
  await expect.poll(() => told.length).toBeGreaterThan(0)
  const uses = told.at(-1)!.uses
  for (let i = 0; i < 3; i++)
    // oxlint-disable-next-line no-await-in-loop -- one after another
    await page.clock.runFor(20_000)
  await page.evaluate(() => {
    document.querySelector("button")!.click()
    document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "a", bubbles: true }))
    document.dispatchEvent(new Event("visibilitychange"))
    window.scrollTo(0, 10)
  })
  await page.clock.runFor(5_000)
  await expect.poll(() => Number(told.at(-1)!.idleMs)).toBeGreaterThanOrEqual(65_000)
  expect(told.at(-1)).toMatchObject({ visible: true, uses })
  const before = told.length
  await page.keyboard.press("Shift")
  await expect.poll(() => told.length).toBeGreaterThan(before)
  expect(told.at(-1)!.uses).toBe(String(Number(uses) + 1))
  expect(Number(told.at(-1)!.idleMs ?? 0)).toBeLessThan(1_000)
})

/** Has the pages of a browser believe that the user went to another window, or came
 * back. */
const looks = (page: Page, away: boolean) =>
  page.evaluate((yes) => {
    document.hasFocus = () => !yes
    window.dispatchEvent(new Event(yes ? "blur" : "focus"))
  }, away)

test("what comes while nobody looks makes one page sound, and is unread until somebody does", async ({
  page,
  context,
}) => {
  const told = reported.get(context)!
  await countNotes(context)
  const provider = await connected(page)
  const other = await context.newPage()
  await other.goto("/settings")
  // It is heard as it is switched on, and then on in all pages.
  const sound = other.getByRole("group", { name: "Sound for new messages" })
  await sound.getByRole("button", { name: "On" }).click()
  await expect.poll(() => notes(other)).toBe(2)

  // One is looked at. Had it made a sound, there would be no other for ten seconds.
  provider.will({ calls: [["say", { text: "It is raining." }]] })
  await row(page, "Ferney").click()
  await write(page, "How is the weather?")
  await expect(said(page, "It is raining.")).toBeVisible()
  await expect(row(page, "Ferney")).not.toContainText("unread")

  const thought = Promise.withResolvers<void>()
  provider.will({ calls: [["say", { text: "Better take one." }]], after: thought.promise })
  await write(page, "Do I need an umbrella?")
  await expect(page.getByText("Ferney is writing")).toBeVisible()
  await other.getByRole("heading", { name: "Settings" }).click()
  const able = () => new Set(told.filter((r) => r.messageSounds).map((r) => r.pageId)).size
  await expect.poll(able, { timeout: 8_000 }).toBe(2)
  await looks(page, true)
  await looks(other, true)
  thought.resolve()
  await expect.poll(() => notes(other)).toBe(4)
  expect(await notes(page)).toBe(0)

  // It is on the screen, and nobody saw it.
  await expect(said(page, "Better take one.")).toBeInViewport()
  await expect(page.getByText("New messages")).toBeVisible()
  await expect(row(page, "Ferney")).toContainText("1 unread")
  await looks(page, false)
  await expect(row(page, "Ferney")).not.toContainText("unread")
  await expect(page.getByText("New messages")).toBeVisible()
  provider.close()
})

test("an answer goes to Telegram once the page is closed", async ({ page, context }) => {
  const provider = await connected(page)
  const token = "654321:made-up-for-this-test"
  const there = await telegram(token, { id: 654321, name: "Ferney", user: "ferney_other_bot" })
  await row(page, "Ferney").click()
  await expect(box(page)).toBeVisible()
  const agentId = new URL(page.url()).pathname.split("/").at(-1)!
  const im = async (method: string, data: object = {}) => {
    const res = await context.request.post(`/rpc/letterati.v1.IMService/${method}`, {
      data: { agentId, ...data },
      headers: { origin: new URL(test.info().project.use.baseURL!).origin },
    })
    expect(res.status(), await res.text()).toBe(200)
    return (await res.json()) as { url: string }
  }
  await im("ConnectTelegram", { token })
  const { url } = await im("CreateIMLink", { platform: "telegram" })
  there.write(`/start ${new URL(url).searchParams.get("start")}`)
  await expect.poll(() => there.sent.join()).toContain("Paired with Ferney")

  provider.will({ calls: [["say", { text: "You are here." }]] })
  await write(page, "Where am I?")
  await expect(said(page, "You are here.")).toBeVisible()
  await expect(said(page, "You are here.")).not.toContainText("Telegram")

  const thought = Promise.withResolvers<void>()
  provider.will({ calls: [["say", { text: "You are gone." }]], after: thought.promise })
  await write(page, "And in a minute?")
  await expect(page.getByText("Ferney is writing")).toBeVisible()
  // It says so with its last breath, and nobody waits until it is forgotten.
  await page.close({ runBeforeUnload: true })
  await setTimeout(1_000)
  thought.resolve()
  await expect.poll(() => there.sent, { timeout: 10_000 }).toContain("You are gone.")
  expect(there.sent).not.toContain("You are here.")

  const back = await context.newPage()
  await back.goto("/")
  await row(back, "Ferney").click()
  await expect(said(back, "You are gone.")).toContainText("Telegram")
  await im("DisconnectIM", { platform: "telegram" })
  there.close()
  provider.close()
})
