import { devices, expect, type Page, test } from "@playwright/test"

import { administer, giveModel } from "./admin"
import { connected } from "./openrouter"
import { session } from "./session"

// Ferney and Voltaire are there and have been through a few things, some of them
// in a room.
test.describe.configure({ mode: "serial" })

const filter = (page: Page, name: string) => page.getByRole("button", { name })
const wakes = (page: Page) => page.getByRole("main").getByRole("region")

async function open(page: Page) {
  await administer(page, "Ferney")
  await page.getByRole("link", { name: "Timeline" }).click()
  await expect(page.getByRole("heading", { name: "Ferney Timeline" })).toBeVisible()
  await expect(wakes(page).first()).toBeVisible()
}

async function choose(page: Page, which: string, what: string) {
  await filter(page, which).click()
  await page.getByRole("menuitemradio", { name: what, exact: true }).click()
}

async function write(page: Page, text: string) {
  await page.goto("/")
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await page.getByRole("textbox").fill(text)
  await page.getByRole("textbox").press("Enter")
}

test("an answer is traced back to what the agent did for it", async ({ page }) => {
  const provider = await connected(page)
  await giveModel(page, "Ferney", "swift-1")
  provider.will(
    {
      calls: [
        ["edit_memory", { name: "Owls", old_text: "They sing", new_text: "They hoot" }],
        ["edit_memory", { name: "Owls", old_text: "", new_text: `${"tu-whit ".repeat(400)}end` }],
      ],
    },
    { calls: [["say", { text: "They hoot at night." }]] },
  )
  await write(page, "What do owls do?")
  await expect(page.getByRole("log").getByText("They hoot at night.")).toBeVisible()

  await open(page)
  const wake = wakes(page).first()
  await expect(wake.getByRole("heading", { name: "Your message" })).toBeVisible()
  await expect(wake.getByText("3 steps")).toBeVisible()
  await expect(wake.getByText("What do owls do?")).toBeVisible()
  await expect(wake.getByRole("paragraph").getByText("They hoot at night.")).toBeVisible()
  // The way it was said is not told as well, and what was not counted is no 0.
  await expect(wake.getByRole("button", { name: "say" })).toHaveCount(0)
  await expect(wake.getByText("OpenRouter · birds/swift-1")).toHaveCount(3)
  await expect(wake.getByText("10 in", { exact: true })).toHaveCount(3)
  await expect(wake.getByText("— cached")).toHaveCount(3)

  const calls = wake.getByRole("button", { name: "edit_memory" })
  await expect(calls).toHaveCount(2)
  await expect(calls.first()).toHaveText(/Failed$/)
  await expect(calls.last()).not.toHaveText(/Failed/)
  await calls.last().click()
  const texts = wake.locator("pre")
  await expect(texts.filter({ hasText: "tu-whit" })).not.toHaveText(/end$/)
  await wake.getByRole("button", { name: "Read all 3,203 characters" }).click()
  await expect(texts.filter({ hasText: "tu-whit" })).toHaveText(/end$/)
  await wake.getByRole("link", { name: "Your chat with Ferney" }).click()
  await expect(page.getByRole("log")).toBeVisible()
  provider.close()
})

test("only some of it is shown, and what is older", async ({ page }) => {
  await open(page)
  const letter = page.getByRole("heading", { name: "Your first letter" })
  const older = page.getByRole("button", { name: "Show older" })
  await expect(letter).toHaveCount(0)
  const parts = page.locator("[data-still]")
  const all = async (): Promise<void> => {
    if (!(await older.isVisible())) return
    // A long wake may go on for more than what comes at once.
    const had = await parts.count()
    await older.click()
    await expect.poll(() => parts.count()).toBeGreaterThan(had)
    await all()
  }
  await all()
  await expect(letter).toBeVisible()

  await choose(page, "What Everything", "Said")
  await expect(page.getByText("They hoot at night.")).toBeVisible()
  await expect(page.getByText("What do owls do?")).toHaveCount(0)
  await expect(page.getByRole("button", { name: "edit_memory" })).toHaveCount(0)
  await choose(page, "What Said", "Tools")
  await expect(page.getByRole("button", { name: "edit_memory" }).first()).toBeVisible()
  await expect(page.getByText("They hoot at night.")).toHaveCount(0)

  await choose(page, "What Tools", "Everything")
  const room = page.getByRole("link", { name: "Sunday", exact: true })
  await choose(page, "Which conversation Everywhere", "Sunday")
  await expect(room.first()).toBeVisible()
  await expect(page.getByRole("main").getByRole("link", { name: "Your chat with" })).toHaveCount(0)

  await filter(page, "Time Until now").click()
  await page.getByLabel("Until when").fill("2020-01-01T12:00")
  await page.getByRole("button", { name: "Show", exact: true }).click()
  await expect(page.getByText("Nothing matches.")).toBeVisible()
  await filter(page, "Time Until").click()
  await page.getByRole("button", { name: "Latest" }).click()
  await expect(room.first()).toBeVisible()
})

test("what goes on now is seen as it happens, and moves nothing", async ({ page, context }) => {
  const provider = await connected(page)
  const other = await context.newPage()
  await open(page)
  const before = wakes(page).first()
  await expect(before.getByText("They hoot at night.")).toBeVisible()
  const stood = (await before.elementHandle())!
  const y = (await stood.boundingBox())!.y

  const done = Promise.withResolvers<void>()
  provider.will(
    { calls: [["edit_memory", { name: "Wrens", old_text: "", new_text: "Small" }]] },
    { calls: [["say", { text: "They are small." }]], after: done.promise },
  )
  await write(other, "And wrens?")
  await expect(page.getByText("And wrens?")).toBeAttached()
  await expect(wakes(page).first().getByText("Going on")).toBeAttached()
  await expect(wakes(page).first().getByRole("button", { name: "edit_memory" })).toBeAttached()
  expect(Math.abs((await stood.boundingBox())!.y - y)).toBeLessThan(2)

  await page.getByRole("button", { name: "It woke again" }).click()
  await expect(page.getByText("And wrens?")).toBeInViewport()
  await expect(page.getByRole("button", { name: "It woke again" })).toHaveCount(0)
  done.resolve()
  await expect(page.getByText("They are small.")).toBeVisible()
  await expect(page.getByText("Going on")).toHaveCount(0)
  await expect(wakes(page).first().getByText("3 steps")).toBeVisible()
  await other.close()
  provider.close()
})

test("on a phone too, and where there is nothing yet", async ({ browser, baseURL }) => {
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const page = await phone.newPage()
  await open(page)
  const tops = await Promise.all(
    ["Which conversation", "What", "Time"].map(async (name) => {
      const at = await page.getByRole("button", { name: new RegExp(`^${name} `) }).boundingBox()
      return at!.y
    }),
  )
  expect(new Set(tops).size).toBe(1)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(412)

  // An agent that woke has heard something, so the core has to say otherwise.
  await page.route(/TimelineService\/ListTimeline$/, (route) => route.fulfill({ json: {} }))
  await page.reload()
  await expect(page.getByText("There is nothing here yet.")).toBeVisible()
  await expect(wakes(page)).toHaveCount(0)
  await phone.close()
})
