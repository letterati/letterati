import { devices, expect, type Page, test } from "@playwright/test"

import { giveModel } from "./admin"
import { inviting, open, pane, shut } from "./aside"
import { connected, type Step } from "./openrouter"
import { session } from "./session"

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
/** One of the portraits at the top, by how it stands. */
const face = (page: Page, name: string, state = "") =>
  page.getByRole("list", { name: "Members" }).getByRole("button", { name: `${name}, ${state}` })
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

test("two agents answer one after another", async ({ page }) => {
  const { ferney, voltaire, close } = await begun(page)
  await row(page, "Where shall we go").click()
  const first = Promise.withResolvers<void>()
  const second = Promise.withResolvers<void>()
  voltaire(say("Through the wood.", ["Ferney"], first.promise))
  ferney(say("By the river.", [], second.promise))
  await box(page).pressSequentially("@everyone And which way?")
  await expect(addressed(page, "everyone")).toBeAttached()
  await noRow(page)
  await box(page).press("Enter")
  // Ferney began the last time.
  await expect(page.getByText("Voltaire is writing")).toBeVisible()
  first.resolve()
  await expect(said(page, "Voltaire").getByText("Through the wood.")).toBeVisible()
  await expect(said(page, "Voltaire").getByText("To Ferney")).toBeVisible()
  await expect(page.getByText("Ferney is writing")).toBeVisible()
  second.resolve()
  await expect(said(page, "Ferney").getByText("By the river.")).toBeVisible()
  await expect(page.getByText("is writing")).toBeHidden()
  // The words say it themselves, and it was for one message.
  const mine = log(page).getByRole("article", { name: "Your message" }).last()
  await expect(mine).toContainText("@everyone And which way?")
  await expect(mine.getByText(/^To /)).toHaveCount(0)
  await expect(recipient(page, "Ferney")).toBeVisible()
  close()
})

test("the user speaks to another one from now on, on every page", async ({ page, context }) => {
  const { voltaire, close } = await begun(page)
  await row(page, "Where shall we go").click()
  const other = await context.newPage()
  await other.goto(page.url())
  await expect(recipient(other, "Ferney")).toBeVisible()
  const mine = log(page).getByRole("article", { name: "Your message" })

  await recipient(page, "Ferney").click()
  await expect(recipient(page, "Voltaire")).toBeVisible()
  await expect(box(page)).toBeFocused()
  await expect(box(page)).toHaveAttribute("placeholder", "Say something to Voltaire…")
  await expect(recipient(other, "Voltaire")).toBeVisible()
  voltaire(say("Sun."))
  await box(page).fill("Rain or sun?")
  await box(page).press("Enter")
  await expect(said(page, "Voltaire").getByText("Sun.")).toBeVisible()
  await expect(mine.last()).toContainText("To Voltaire")

  // By key, wherever one is.
  await box(page).pressSequentially("well")
  await page.keyboard.press("Alt+/")
  await expect(recipient(page, "Ferney")).toBeVisible()
  await expect(box(page)).toHaveValue("well")
  await expect(page.getByRole("status").getByText("Speaking to Ferney")).toBeAttached()
  await expect(recipient(other, "Ferney")).toBeVisible()
  // Every press counts, though the core hears of them one after another.
  await page.keyboard.press("Alt+/")
  await page.keyboard.press("Alt+/")
  await page.keyboard.press("Alt+/")
  await expect(recipient(other, "Voltaire")).toBeVisible()
  await page.keyboard.press("Alt+/")
  await expect(recipient(other, "Ferney")).toBeVisible()

  // What the core did not do does not stay on the page.
  await page.route(/RoomService\/SetRecipient$/, (route) => route.abort())
  await recipient(page, "Ferney").click()
  await expect(page.getByRole("alert")).toHaveText("That didn’t work. Try again.")
  await expect(recipient(page, "Ferney")).toBeVisible()
  await page.unroute(/RoomService\/SetRecipient$/)

  // Whoever it was for has left before the page knew: the words come back.
  await page.route(/ConversationService\/Say$/, (route) =>
    route.fulfill({ status: 400, json: { code: "failed_precondition", message: "nobody" } }),
  )
  await box(page).press("Enter")
  await expect(page.getByRole("alert")).toContainText("so it wasn’t sent")
  await expect(box(page)).toHaveValue("well")
  await expect(log(page).getByText("well", { exact: true })).toHaveCount(0)
  await box(page).fill("")
  await expect(page.getByRole("alert")).toHaveCount(0)
  await other.close()
  close()
})

test("a reply is for whoever it answers, and leads back to that", async ({ page }) => {
  const { voltaire, shown, close } = await begun(page)
  await row(page, "Where shall we go").click()
  const sun = said(page, "Voltaire").filter({ hasText: "Sun." }).last()
  const answers = page.locator("form").getByRole("blockquote", { name: "In reply to Voltaire" })
  await sun.hover()
  await sun.getByRole("button", { name: "Reply" }).click()
  await expect(answers).toHaveText(/^Voltaire Sun\.$/)
  await expect(box(page)).toBeFocused()
  await expect(addressed(page, "Voltaire")).toBeAttached()
  await noRow(page)
  await page.keyboard.press("Escape")
  await expect(answers).toHaveCount(0)
  await expect(recipient(page, "Ferney")).toBeVisible()

  // It is kept with the words, until they are sent.
  await sun.hover()
  await sun.getByRole("button", { name: "Reply" }).click()
  await box(page).fill("With wind?")
  await page.reload()
  await expect(answers).toBeVisible()
  const first = page.locator("[data-event]", { hasText: "Rain or sun?" }).last()
  const number = (await first.getAttribute("data-event"))!
  voltaire({ calls: [["say", { text: "I said sun.", reply_to: `#${number}` }]] })
  await box(page).press("Enter")
  await expect(answers).toHaveCount(0)
  await expect(recipient(page, "Ferney")).toBeVisible()
  const mine = log(page).getByRole("article", { name: "Your message" }).last()
  await expect(mine.getByRole("blockquote")).toHaveText(/^Voltaire Sun\.$/)
  const answer = said(page, "Voltaire").filter({ hasText: "I said sun." })
  await expect(answer.getByRole("blockquote")).toHaveText(/^You Rain or sun\?$/)
  expect(shown()).toMatch(/\[In reply to #\d+, by you\]\\n> Sun\.\\nWith wind\?/)

  await answer.getByRole("blockquote").getByRole("button").click()
  await expect(page.locator(`[data-event="${number}"]`)).toBeFocused()
  close()
})

test("two clicks on a portrait nudge, and so do its key and a name alone", async ({ page }) => {
  const { ferney, voltaire, close } = await begun(page)
  await row(page, "Where shall we go").click()
  const nudged = (name: string) => log(page).getByText(`You nudged ${name}`)
  const over = async (by: string, text: string) => {
    await expect(said(page, by).getByText(text)).toBeVisible()
    await expect(page.getByText("is writing")).toBeHidden()
  }
  ferney(quiet)
  await box(page).fill("Something for Ferney.")
  await box(page).press("Enter")
  await expect(log(page).getByText("Something for Ferney.")).toBeVisible()

  await beside(page, "Voltaire").click()
  await page.waitForTimeout(600)
  await beside(page, "Voltaire").click()
  await page.waitForTimeout(600)
  await expect(nudged("Voltaire")).toHaveCount(0)
  voltaire(say("I have seen it."))
  await beside(page, "Voltaire").dblclick()
  await expect(nudged("Voltaire")).toHaveCount(1)
  await over("Voltaire", "I have seen it.")
  await expect(recipient(page, "Ferney")).toBeVisible()

  voltaire(say("Seen again."))
  await beside(page, "Voltaire").focus()
  await page.keyboard.press("Enter")
  await expect(nudged("Voltaire")).toHaveCount(2)
  await over("Voltaire", "Seen again.")

  voltaire(say("By my name."))
  await expect(page.getByRole("button", { name: "Send" })).toBeDisabled()
  await box(page).pressSequentially("@Voltaire")
  await box(page).press("Enter")
  await expect(box(page)).toHaveValue("@Voltaire ")
  await noRow(page)
  await box(page).press("Enter")
  await expect(nudged("Voltaire")).toHaveCount(3)
  await expect(box(page)).toHaveValue("")
  await expect(recipient(page, "Ferney")).toBeVisible()
  await over("Voltaire", "By my name.")

  ferney(quiet)
  voltaire(quiet)
  await box(page).pressSequentially("@everyone")
  await box(page).press("Enter")
  await box(page).press("Enter")
  await expect(nudged("Voltaire")).toHaveCount(4)
  await expect(nudged("Ferney")).toHaveCount(1)

  await page.route(/RoomService\/Nudge$/, (route) => route.abort())
  await beside(page, "Voltaire").dblclick()
  await expect(log(page).getByRole("alert")).toHaveText("That didn’t work. Try again.")
  close()
})

test("the portraits at the top tell how much each has not seen", async ({ page, browser }) => {
  const { ferney, voltaire, close } = await begun(page)
  await row(page, "Where shall we go").click()
  const nudged = log(page).getByText("You nudged Voltaire")
  await expect(face(page, "Voltaire")).toBeVisible()
  ferney(say("I have heard you."))
  await box(page).fill("Ferney, and only Ferney.")
  await box(page).press("Enter")
  await expect(said(page, "Ferney").getByText("I have heard you.")).toBeVisible()
  const before = await nudged.count()
  const unread = face(page, "Voltaire", "2 unread")
  // Its letter, and the number.
  await expect(unread).toHaveText("V2")
  await expect(face(page, "Ferney", "Up to date")).toHaveText("F")

  const tip = page.getByText("2 unread", { exact: true })
  await unread.hover()
  await expect(tip).toBeVisible()
  await page.mouse.move(400, 400)
  await expect(tip).toBeHidden()
  // With a finger there is no hovering, and one tap tells it.
  const { defaultBrowserType: _, ...pixel } = devices["Pixel 7"]
  const phone = await browser.newContext({ ...pixel, storageState: session })
  const small = await phone.newPage()
  await small.goto(page.url())
  await face(small, "Voltaire", "2 unread").tap()
  await expect(small.getByText("2 unread", { exact: true })).toBeVisible()
  await small.waitForTimeout(600)
  await expect(small.getByText("2 unread", { exact: true })).toBeVisible()
  await log(small).tap()
  await expect(small.getByText("2 unread", { exact: true })).toBeHidden()
  await phone.close()

  await expect(nudged).toHaveCount(before)
  voltaire(say("So have I."))
  await unread.dblclick()
  await expect(nudged).toHaveCount(before + 1)
  await expect(said(page, "Voltaire").getByText("So have I.")).toBeVisible()
  await expect(face(page, "Voltaire", "Up to date")).toHaveText("V")
  // What it said, Ferney has not seen.
  await expect(face(page, "Ferney", "1 unread")).toHaveText("F1")
  ferney(quiet)
  await face(page, "Ferney").focus()
  await page.keyboard.press("Enter")
  await expect(log(page).getByText("You nudged Ferney").last()).toBeVisible()
  await expect(face(page, "Ferney", "Up to date")).toBeVisible()
  close()
})

test("of several this browser kept from before, the first who is there is chosen", async ({
  page,
}) => {
  await page.goto("/")
  const ids = await Promise.all(
    ["Voltaire", "Ferney"].map(async (name) =>
      (await row(page, name).first().getAttribute("href"))!.split("/").pop(),
    ),
  )
  await page.evaluate(
    (to) => localStorage.setItem("letterati.unsent", JSON.stringify({ "rooms/new/to": to })),
    ["gone", ...ids].join(),
  )
  await page.goto("/rooms/new")
  await expect(page.getByRole("button", { pressed: true })).toHaveCount(1)
  await expect(page.getByRole("button", { name: "Voltaire", pressed: true })).toBeVisible()
  await expect(page.getByRole("heading", { name: "Voltaire", exact: true })).toBeVisible()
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

test("what is said in a room is unread until a page shows it", async ({ page }) => {
  const { ferney, close } = await begun(page)
  await row(page, "Sunday").click()
  const thought = Promise.withResolvers<void>()
  ferney(say("We walk.", null, thought.promise))
  await box(page).pressSequentially("@Ferney is that settled?")
  await box(page).press("Enter")
  await expect(page.getByText("Ferney is writing")).toBeVisible()
  await row(page, "Ferney").click()
  thought.resolve()
  await expect(row(page, "Sunday").getByText("1 unread")).toBeAttached()
  await row(page, "Sunday").click()
  await expect(said(page, "Ferney").getByText("We walk.")).toBeVisible()
  await expect(row(page, "Sunday").getByText("unread")).toHaveCount(0)
  close()
})

test("one that is stuck is named, and does not hold up the others", async ({ page }) => {
  const { ferney, voltaire, close } = await begun(page)
  await row(page, "Sunday").click()
  ferney({ status: 402, message: "Insufficient credits" })
  voltaire(say("I bring bread."))
  await box(page).pressSequentially("@everyone What do we take along?")
  await box(page).press("Enter")
  await expect(said(page, "Voltaire").getByText("I bring bread.")).toBeVisible()
  const why = page.getByText("The quota at OpenRouter is used up.")
  await expect(why).toBeVisible()
  await expect(page.locator("footer").getByRole("paragraph").getByText("Ferney")).toBeVisible()
  await expect(row(page, "Sunday").getByText("Stuck")).toBeVisible()
  // It is stuck there, and nowhere else.
  await expect(row(page, "Ferney").getByText("Stuck")).toHaveCount(0)
  ferney(say("And I the cheese."))
  await page.getByRole("button", { name: "Try again" }).click()
  await expect(said(page, "Ferney").getByText("And I the cheese.")).toBeVisible()
  await expect(why).toBeHidden()
  close()
})

test("on a phone a room is opened, named in and left by touch", async ({ browser, baseURL }) => {
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const page = await phone.newPage()
  await page.goto("/")
  await row(page, "Sunday").tap()
  await expect(side(page)).toBeHidden()
  await page.getByRole("button", { name: "Say it to somebody" }).tap()
  await page.getByRole("option", { name: "Voltaire" }).tap()
  await expect(box(page)).toHaveValue("@Voltaire ")
  await noRow(page)
  await box(page).fill("")
  await box(page).blur()
  await recipient(page, "Ferney").tap()
  await expect(recipient(page, "Voltaire")).toBeVisible()
  await expect(box(page)).not.toBeFocused()
  await recipient(page, "Voltaire").tap()
  // The keyboard stays where it is up.
  await box(page).tap()
  await recipient(page, "Ferney").tap()
  await expect(recipient(page, "Voltaire")).toBeVisible()
  await expect(box(page)).toBeFocused()
  await recipient(page, "Voltaire").tap()
  await expect(recipient(page, "Ferney")).toBeVisible()
  const before = await log(page).getByText("You nudged Voltaire").count()
  await beside(page, "Voltaire").tap()
  await beside(page, "Voltaire").tap()
  await expect(log(page).getByText("You nudged Voltaire")).toHaveCount(before + 1)
  await page.getByRole("button", { name: "Side pane" }).tap()
  await expect(page.getByRole("button", { name: "Remove Ferney" })).toBeInViewport()
  await expect(page.getByRole("button", { name: "Archive", exact: true })).toBeInViewport()
  // It covers the conversation, and the way back is the browser's as well.
  expect((await pane(page).boundingBox())!.width).toBe(page.viewportSize()!.width)
  await page.getByRole("button", { name: "Back to the conversation" }).tap()
  await expect(pane(page)).toBeHidden()
  await page.goForward()
  await expect(pane(page)).toBeVisible()
  await page.goBack()
  await expect(pane(page)).toBeHidden()
  await page.getByRole("link", { name: "Back" }).tap()
  await row(page, "New room").tap()
  await expect(page.getByRole("button", { name: "Ferney" })).toBeInViewport()
  await expect(box(page)).toBeInViewport()
  // Only a finger on the box itself brings up the keyboard.
  await page.getByRole("button", { name: "Ferney" }).tap()
  await expect(page.getByRole("button", { name: "Ferney", pressed: true })).toBeVisible()
  await expect(box(page)).not.toBeFocused()
  await expect(box(page)).toBeInViewport()
  await page.getByRole("link", { name: "Back" }).tap()
  await expect(row(page, "Sunday")).toBeVisible()
  await phone.close()
})
