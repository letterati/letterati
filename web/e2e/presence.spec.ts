import { setTimeout } from "node:timers/promises"

import { type BrowserContext, expect, type Page, test } from "@playwright/test"

import { connected } from "./openrouter"
import { telegram } from "./telegram"

// Ferney and Voltaire are there, and nobody is connected to Telegram. Every page
// of a test has the focus, so opening one is doing something there.
test.describe.configure({ mode: "serial" })

interface Report {
  pageId: string
  visible?: boolean
  uses?: string
  idleMs?: string
  readingId?: string
  sounds?: boolean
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
/** How many notes a page has begun to play. */
const notes = (page: Page) =>
  page.evaluate(() => Number(document.documentElement.dataset.notes ?? 0))
async function write(page: Page, text: string) {
  await box(page).fill(text)
  await box(page).press("Enter")
}

test("a page tells when it is used, and not that it is open", async ({ page, context }) => {
  const told = reports(context)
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

test("one of two pages makes a sound, and none beside whoever reads along", async ({
  page,
  context,
}) => {
  test.setTimeout(60_000)
  const told = reports(context)
  // It is asked to, whether or not the machine has a loudspeaker.
  await context.addInitScript(() => {
    const start = OscillatorNode.prototype.start
    OscillatorNode.prototype.start = function (...when) {
      const { dataset } = document.documentElement
      dataset.notes = String(Number(dataset.notes ?? 0) + 1)
      start.apply(this, when)
    }
  })
  const provider = await connected(page)
  const other = await context.newPage()
  await other.goto("/admin/core")

  const thought = Promise.withResolvers<void>()
  provider.will({ calls: [["say", { text: "It is still raining." }]], after: thought.promise })
  await row(page, "Ferney").click()
  await write(page, "Do I need an umbrella?")
  await expect(page.getByText("Ferney is writing")).toBeVisible()
  await page.getByRole("link", { name: "Settings" }).click()
  await other.getByRole("heading", { name: "About Letterati" }).click()
  // Both can, and the core knows it.
  const able = () => new Set(told.filter((r) => r.sounds).map((r) => r.pageId)).size
  await expect.poll(able, { timeout: 8_000 }).toBe(2)
  // There may just have been a sound for the test before.
  await page.waitForTimeout(10_000)
  thought.resolve()
  await expect.poll(() => notes(other)).toBe(2)
  expect(await notes(page)).toBe(0)

  // Another may come once ten seconds are over. The words are read as they come.
  await page.waitForTimeout(10_000)
  provider.will({ calls: [["say", { text: "Not any more." }]] })
  await row(page, "Ferney").click()
  await write(page, "And now?")
  await expect.poll(() => told.at(-1)!.readingId ?? "").not.toBe("")
  await expect(said(page, "Not any more.")).toBeVisible()
  await page.waitForTimeout(500)
  expect((await notes(page)) + (await notes(other))).toBe(2)

  // Switched off in one, it is off in all, and can still be listened to.
  await page.getByRole("link", { name: "Settings" }).click()
  await page.getByRole("button", { name: "Off", exact: true }).click()
  const from = told.length
  const last = () => new Map(told.slice(from).map((r) => [r.pageId, !!r.sounds]))
  await expect.poll(() => [...last().values()], { timeout: 8_000 }).toEqual([false, false])
  await page.getByRole("button", { name: "Listen" }).click()
  await expect.poll(() => notes(page)).toBe(2)
  provider.close()
})

test("an answer goes to Telegram once the page is closed", async ({ page, context }) => {
  test.setTimeout(60_000)
  // The pages of the test before ended without a word, as in a crash, and count
  // until the core forgets them.
  await setTimeout(15_000)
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
