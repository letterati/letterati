import { expect, type Page, test } from "@playwright/test"

import { giveModel } from "./admin"
import { inviting, open, shut } from "./aside"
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
/** Whom the box says it writes to. */
const addressed = (page: Page, name: string) =>
  page.locator("form label", { hasText: `To ${name}` })
/** What says whom the words go to that name nobody, and changes it. */
const switcher = (page: Page, now: string, other: string) =>
  page.getByRole("button", { name: `To ${now}. Switch to ${other}`, exact: true })
const recipient = (page: Page, now: "Ferney" | "Voltaire") =>
  switcher(page, now, now === "Ferney" ? "Voltaire" : "Ferney")
/** The @ in the words says it, so the box does not. */
const noRow = (page: Page) => expect(page.getByRole("button", { name: /^To / })).toHaveCount(0)
/** The last portrait beside what somebody said. */
const beside = (page: Page, name: string) =>
  log(page)
    .getByRole("button", { name: `Nudge ${name}` })
    .last()
const say = (text: string, to: string[] | null = null, after?: Promise<void>): Step => ({
  calls: [["say", { text, to }]],
  after,
})
const quiet: Step = { calls: [] }

async function begun(page: Page) {
  const provider = await connected(page)
  await giveModel(page, "Ferney", "swift-1")
  await giveModel(page, "Voltaire", "swift-2")
  await page.goto("/")
  await expect(row(page, "New room")).toBeVisible()
  return {
    ferney: (...steps: Step[]) => provider.willAs("birds/swift-1", ...steps),
    voltaire: (...steps: Step[]) => provider.willAs("birds/swift-2", ...steps),
    shown: provider.shown,
    close: provider.close,
  }
}

test("a room is opened with one agent, and another is invited there", async ({ page }) => {
  const { ferney, voltaire, close } = await begun(page)
  await row(page, "New room").click()
  const portrait = (name: string) => page.getByRole("button", { name, exact: true })
  const heading = (name: string) => page.getByRole("heading", { name, exact: true })
  const status = page.getByRole("main").getByRole("status")
  const asks = "Who do you want to talk to?"
  await expect(heading(asks)).toBeVisible()
  await expect(status).toHaveText("")
  const { y } = (await box(page).boundingBox())!
  await box(page).fill("Where shall we go on Sunday?")
  await box(page).press("Enter")
  await expect(status).toHaveText("Choose somebody first, then send.")
  await expect(box(page)).toHaveValue("Where shall we go on Sunday?")

  // After the mouse one goes on writing, after the keyboard one may choose on.
  await portrait("Voltaire").click()
  await expect(portrait("Voltaire")).toHaveAttribute("aria-pressed", "true")
  await expect(portrait("Ferney")).toHaveAttribute("aria-pressed", "false")
  await expect(heading("Voltaire")).toBeVisible()
  await expect(addressed(page, "Voltaire")).toBeAttached()
  await expect(status).toHaveText("This opens a room of its own, for one matter.")
  await expect(box(page)).toBeFocused()
  await portrait("Ferney").focus()
  await page.keyboard.press("Space")
  await expect(portrait("Ferney")).toHaveAttribute("aria-pressed", "true")
  await expect(portrait("Voltaire")).toHaveAttribute("aria-pressed", "false")
  await expect(portrait("Ferney")).toBeFocused()
  await expect(heading("Ferney")).toBeVisible()
  await expect(addressed(page, "Ferney")).toBeAttached()
  // The same one again is let go, and nothing has moved by all this.
  await page.keyboard.press("Enter")
  await expect(page.getByRole("button", { pressed: true })).toHaveCount(0)
  await expect(heading(asks)).toBeVisible()
  await expect(status).toHaveText("")
  expect((await box(page).boundingBox())!.y).toBe(y)
  const group = page.getByRole("group", { name: asks })
  await expect(group).toHaveAccessibleDescription("Only one can be chosen. Press again to let go.")
  await expect(group.getByRole("button")).toHaveText([/^F/, /^V/])
  await portrait("Ferney").click()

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
  await expect(page.getByRole("heading", { name: "Where shall we go on Sunday?" })).toBeVisible()
  await expect(row(page, "Where shall we go on Sunday?")).toHaveCount(1)
  await expect(page.getByText("Ferney is writing")).toBeVisible()
  await expect(row(page, "Where shall we go").getByText("Working")).toBeAttached()
  first.resolve()
  await expect(said(page, "Ferney").getByText("To the hills.")).toBeVisible()

  voltaire(say("To the garden."))
  const details = await open(page)
  await inviting(page)
  await details.getByRole("button", { name: "Invite Voltaire" }).click()
  await expect(details.getByRole("button", { name: "Remove Voltaire" })).toBeVisible()
  // Of what a coding agent works with there is nothing where none is.
  await expect(details.getByRole("tab")).toHaveCount(0)
  await shut(page)
  await expect(said(page, "Voltaire").getByText("To the garden.")).toBeVisible()
  await expect(page.getByText("is writing")).toBeHidden()

  await row(page, "New room").click()
  await expect(box(page)).toHaveValue("")
  await expect(page.getByRole("button", { pressed: true })).toHaveCount(0)
  close()
})

test("only whoever is named with an @ answers", async ({ page }) => {
  const { ferney, voltaire, close } = await begun(page)
  await row(page, "Where shall we go").click()
  await box(page).pressSequentially("@")
  const list = page.getByRole("listbox", { name: "Whom it is for" })
  await expect(list.getByRole("option")).toHaveText([/Ferney/, /Voltaire/, /everyone/])
  await expect(list.getByRole("option", { selected: true })).toHaveText(/Ferney/)
  await box(page).press("ArrowDown")
  await box(page).press("Enter")
  await expect(list).toBeHidden()
  await expect(addressed(page, "Voltaire")).toBeAttached()
  await noRow(page)
  await expect(box(page)).toBeFocused()
  await expect(box(page)).toHaveValue("@Voltaire ")
  // It comes back once the name is no more.
  await box(page).press("Backspace")
  await box(page).press("Backspace")
  await expect(recipient(page, "Ferney")).toBeVisible()
  await expect(list).toBeVisible()
  await box(page).press("Escape")
  await box(page).fill("")
  await box(page).pressSequentially("Of @types/node")
  await expect(recipient(page, "Ferney")).toBeVisible()
  await box(page).fill("")

  // Written out, it names as well; and one may mean the sign itself.
  await box(page).pressSequentially("Lunch @")
  await box(page).press("Escape")
  await expect(list).toBeHidden()
  await box(page).fill("")
  await box(page).pressSequentially("@voltaire which garden?")
  await noRow(page)
  await page.reload()
  await expect(box(page)).toHaveValue("@voltaire which garden?")
  await expect(addressed(page, "Voltaire")).toBeAttached()
  await noRow(page)

  voltaire(say("My own."))
  ferney(say("Nobody asked me.", []))
  await box(page).press("Enter")
  await expect(said(page, "Voltaire").getByText("My own.")).toBeVisible()
  const mine = log(page).getByRole("article", { name: "Your message" }).last()
  await expect(mine).toContainText("@voltaire which garden?")
  await expect(mine.getByText(/^To /)).toHaveCount(0)
  // What comes next is for Ferney again.
  await expect(recipient(page, "Ferney")).toBeVisible()

  // Ferney still has those words, and says them once somebody asks it.
  await expect(page.getByText("Nobody asked me.")).toHaveCount(0)
  voltaire(quiet)
  await box(page).pressSequentially("@everyone And now both.")
  await box(page).press("Enter")
  await expect(said(page, "Ferney").getByText("Nobody asked me.")).toBeVisible()
  close()
})

test("agents are taken out and invited, and the topic changes", async ({ page, context }) => {
  const { voltaire, close } = await begun(page)
  await row(page, "Where shall we go").click()
  const other = await context.newPage()
  await other.goto(page.url())
  const details = await open(page)
  await details.getByRole("button", { name: "Remove Voltaire" }).click()
  await expect(details.getByText("Voltaire stops at once")).toBeVisible()
  await details.getByRole("button", { name: "Keep it here" }).click()
  await details.getByRole("button", { name: "Remove Voltaire" }).click()
  await details.getByRole("button", { name: "Remove Voltaire" }).click()
  await expect(details.getByRole("button", { name: "Remove Voltaire" })).toHaveCount(0)
  await expect(log(other).getByText("You took Voltaire out")).toBeVisible()
  await noRow(other)
  await expect(beside(other, "Ferney")).toHaveCount(0)

  voltaire(say("Back again."))
  await inviting(page)
  await details.getByRole("button", { name: "Invite Voltaire" }).click()
  await expect(details.getByRole("button", { name: "Remove Voltaire" })).toBeVisible()
  // The first time was when the room was new.
  await expect(log(other).getByText("You brought Voltaire in")).toHaveCount(2)
  await expect(said(other, "Voltaire").getByText("Back again.")).toBeVisible()

  await details.getByRole("textbox", { name: "Topic" }).fill("Sunday")
  await details.getByRole("button", { name: "Rename" }).click()
  await expect(row(other, "Sunday")).toBeVisible()
  await expect(other.getByRole("heading", { name: "Sunday" })).toBeVisible()
  await expect(log(other).getByText("You changed the topic to “Sunday”")).toBeVisible()
  await shut(page)
  close()
})

test("a room is stopped, archived, and comes back with the next word", async ({ page }) => {
  const { ferney, voltaire, close } = await begun(page)
  await row(page, "Sunday").click()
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
  await expect(row(page, "Sunday")).toHaveCount(0)
  await expect(page).not.toHaveURL(/rooms/)
  await row(page, "Archived rooms").click()
  await page.getByRole("main").getByRole("link", { name: "Sunday" }).click()
  await expect(page.getByText("Archived. It comes back")).toBeVisible()
  await expect(page.getByText("Too late.")).toHaveCount(0)
  await expect(beside(page, "Ferney")).toHaveCount(0)

  await box(page).fill("Shall we walk, then?")
  await box(page).press("Enter")
  await expect(row(page, "Sunday")).toBeVisible()
  await expect(page.getByText("Archived. It comes back")).toBeHidden()
  await row(page, "Archived rooms").click()
  await expect(page.getByText("No room is archived.")).toBeVisible()

  // Put back from the page of the archived ones, where one stays.
  await side(page).getByRole("link", { name: "Sunday" }).hover()
  await side(page).getByRole("button", { name: "Archive “Sunday”" }).click()
  await page.getByRole("textbox", { name: "Search topics" }).fill("sun")
  const found = page.getByRole("main").getByRole("link", { name: "Sunday" })
  await found.click()
  await page.getByRole("link", { name: "Back" }).click()
  await expect(page.getByRole("textbox", { name: "Search topics" })).toHaveValue("sun")
  await found.hover()
  await page.getByRole("button", { name: "Unarchive “Sunday”" }).click()
  await expect(row(page, "Sunday")).toBeVisible()
  await expect(found).toHaveCount(0)
  close()
})
