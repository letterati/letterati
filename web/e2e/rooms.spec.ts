import { expect, type Page, test } from "@playwright/test"

import { giveModel } from "./admin"
import { inviting, member, open, shut } from "./aside"
import { connected, type Step } from "./openrouter"

// Ferney and Voltaire are there and awake. Each gets a model of its own, so
// that they can be told apart.
test.describe.configure({ mode: "serial" })

const side = (page: Page) => page.getByRole("navigation", { name: "Main" })
const row = (page: Page, name: string) => side(page).getByRole("link", { name })
const box = (page: Page) => page.locator("form textarea")
const log = (page: Page) => page.getByRole("log")
const said = (page: Page, by: string) =>
  log(page).getByRole("article", { name: `Message from ${by}` })
/** The last portrait beside what somebody said. */
const beside = (page: Page, name: string) =>
  log(page)
    .getByRole("button", { name: `Nudge ${name}` })
    .last()
const say = (text: string, to: string[] | null = null, after?: Promise<void>): Step => ({
  calls: [["say", { text, to }]],
  after,
})

async function begun(page: Page) {
  const provider = await connected(page)
  await giveModel(page, "Ferney", "swift-1")
  await giveModel(page, "Voltaire", "swift-2")
  await page.goto("/")
  await expect(row(page, "New room")).toBeVisible()
  return {
    ferney: (...steps: Step[]) => provider.willAs("birds/swift-1", ...steps),
    voltaire: (...steps: Step[]) => provider.willAs("birds/swift-2", ...steps),
    close: provider.close,
  }
}
const topic = "Where shall we go on Sunday?"

test("a room is opened with one agent, and another is invited there", async ({ page }) => {
  const { ferney, voltaire, close } = await begun(page)
  await row(page, "New room").click()
  await page.getByRole("button", { name: "Ferney", exact: true }).click()
  await box(page).fill(topic)

  // The core hears it, but its answer gets lost. It stays one room.
  await page.route(/RoomService\/Open$/, async (route) => {
    await route.fetch()
    await route.abort()
  })
  const first = Promise.withResolvers<void>()
  ferney(say("To the hills.", null, first.promise))
  await box(page).press("Enter")
  await expect(page.getByRole("alert")).toBeVisible()
  await page.unroute(/RoomService\/Open$/)
  await box(page).press("Enter")
  await expect(page).toHaveURL(/\/rooms\/[0-9a-f-]{36}$/)
  await expect(page.getByRole("heading", { name: topic })).toBeVisible()
  await expect(row(page, topic)).toHaveCount(1)
  await expect(page.getByText("Ferney is writing")).toBeVisible()
  await expect(row(page, topic).getByText("Working")).toBeAttached()
  first.resolve()
  await expect(said(page, "Ferney").getByText("To the hills.")).toBeVisible()

  voltaire(say("To the garden."))
  const details = await open(page)
  await inviting(page)
  await details.getByRole("button", { name: "Invite Voltaire" }).click()
  await expect(member(page, "Voltaire")).toBeVisible()
  await shut(page)
  await expect(said(page, "Voltaire").getByText("To the garden.")).toBeVisible()
  await expect(page.getByText("is writing")).toBeHidden()
  close()
})

test("a room is stopped, archived, and comes back with the next word", async ({ page }) => {
  const { ferney, voltaire, close } = await begun(page)
  await row(page, topic).click()
  const never = Promise.withResolvers<void>()
  for (const one of [ferney, voltaire]) one(say("Too late.", null, never.promise))
  await box(page).fill("Shall we take the train?")
  await box(page).press("Enter")
  await expect(page.getByText("is writing")).toBeVisible()
  await page.getByRole("button", { name: "Stop" }).click()
  await expect(log(page).getByText("You stopped the room")).toBeVisible()
  await expect(page.getByRole("button", { name: "Stop" })).toBeHidden()
  never.resolve()

  await open(page)
  await page.getByRole("button", { name: "Archive", exact: true }).click()
  await expect(row(page, topic)).toHaveCount(0)
  await expect(page).not.toHaveURL(/rooms/)
  await row(page, "Archived rooms").click()
  await page.getByRole("main").getByRole("link", { name: topic }).click()
  await expect(page.getByText("Archived. It comes back")).toBeVisible()
  await expect(page.getByText("Too late.")).toHaveCount(0)
  await expect(beside(page, "Ferney")).toHaveCount(0)

  ferney(say("On foot, then.", []))
  await box(page).fill("Shall we walk, then?")
  await box(page).press("Enter")
  await expect(row(page, topic)).toBeVisible()
  await expect(page.getByText("Archived. It comes back")).toBeHidden()
  // It wakes some seconds later, and would take the answer meant for another test.
  await expect(said(page, "Ferney").getByText("On foot, then.")).toBeVisible()
  await expect(page.getByText("is writing")).toBeHidden()
  close()
})

test("a name, a list and code are sent as they were typed, and the name stands out", async ({
  page,
}) => {
  const { voltaire, close } = await begun(page)
  await row(page, topic).click()
  voltaire(say("The first one.", []))
  await box(page).pressSequentially("@Vol")
  await page.keyboard.press("Enter")
  // The sign goes on by itself, until nothing is written behind it.
  await page.keyboard.type("which?")
  await page.keyboard.press("Shift+Enter")
  await page.keyboard.type("1. Ask `@Ferney`")
  await page.keyboard.press("Shift+Enter")
  await page.keyboard.type("Walk")
  await page.keyboard.press("Shift+Enter")
  await page.keyboard.press("Shift+Enter")
  await page.keyboard.type("Well?")
  const typed = "@Voltaire which?\n1. Ask `@Ferney`\n2. Walk\nWell?"
  await expect(box(page)).toHaveValue(typed)
  await page.keyboard.press("Enter")
  await expect(said(page, "Voltaire").getByText("The first one.")).toBeVisible()
  const own = log(page).locator(".lt-message--own").last()
  await page.reload()
  await expect(own.locator("strong")).toHaveText("@Voltaire")
  await expect(own.locator("code")).toHaveText("`@Ferney`")
  close()
})
