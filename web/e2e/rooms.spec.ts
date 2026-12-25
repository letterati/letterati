import { devices, expect, type Page, test } from "@playwright/test"

import { connected, type Step } from "./openrouter"
import { session } from "./session"

// Ferney and Voltaire are there and awake. Each gets a model of its own, so
// that they can be told apart.
test.describe.configure({ mode: "serial" })

const side = (page: Page) => page.getByRole("navigation", { name: "Main" })
const row = (page: Page, name: string) => side(page).getByRole("link", { name })
const box = (page: Page) => page.getByRole("textbox")
const log = (page: Page) => page.getByRole("log")
const said = (page: Page, by: string) =>
  log(page).getByRole("article", { name: `Message from ${by}` })
/** Whom the box says it writes to. */
const addressed = (page: Page, name: string) =>
  page.locator("form label", { hasText: `To ${name}` })
const about = (page: Page) => page.getByRole("button", { name: "Who is here" })
const say = (text: string, to: string[] | null = null, after?: Promise<void>): Step => ({
  calls: [["say", { text, to }]],
  after,
})
const quiet: Step = { calls: [] }

async function begun(page: Page) {
  const provider = await connected(page)
  await page.goto("/admin/models")
  for (const [name, model] of [
    ["Ferney", "swift-1"],
    ["Voltaire", "swift-2"],
  ] as const) {
    const choice = page.getByRole("combobox", { name, exact: true })
    // oxlint-disable no-await-in-loop -- one after the other, as anybody would
    await choice.click()
    await page.getByRole("option", { name: model, exact: true }).click()
    await expect(choice).toHaveValue(model)
    // oxlint-enable no-await-in-loop
  }
  await page.goto("/")
  await expect(row(page, "New room")).toBeVisible()
  return {
    ferney: (...steps: Step[]) => provider.willAs("birds/swift-1", ...steps),
    voltaire: (...steps: Step[]) => provider.willAs("birds/swift-2", ...steps),
    close: provider.close,
  }
}

/** The dialog that says who is there. */
async function members(page: Page) {
  await about(page).click()
  return page.getByRole("dialog", { name: "About this room" })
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
  const dialog = await members(page)
  await dialog.getByRole("button", { name: "Invite Voltaire" }).click()
  await expect(dialog.getByRole("button", { name: "Remove Voltaire" })).toBeVisible()
  await dialog.getByRole("button", { name: "Close" }).click()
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
  await box(page).fill("And which way?")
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
  await expect(list.getByRole("option")).toHaveText([/Ferney/, /Voltaire/])
  await expect(list.getByRole("option", { selected: true })).toHaveText(/Ferney/)
  await box(page).press("ArrowDown")
  await box(page).press("Enter")
  await expect(list).toBeHidden()
  await expect(addressed(page, "Voltaire")).toBeVisible()
  await expect(box(page)).toBeFocused()
  await expect(box(page)).toHaveValue("")
  await box(page).press("Backspace")
  await expect(addressed(page, "Voltaire")).toBeHidden()

  // Written out, it names as well; and one may mean the sign itself.
  await box(page).pressSequentially("Lunch @")
  await box(page).press("Escape")
  await expect(list).toBeHidden()
  await box(page).fill("")
  await box(page).pressSequentially("@voltaire which garden?")
  await expect(box(page)).toHaveValue("which garden?")
  await expect(addressed(page, "Voltaire")).toBeVisible()
  await page.reload()
  await expect(box(page)).toHaveValue("which garden?")
  await expect(addressed(page, "Voltaire")).toBeVisible()

  voltaire(say("My own."))
  ferney(say("Nobody asked me.", []))
  await box(page).press("Enter")
  await expect(said(page, "Voltaire").getByText("My own.")).toBeVisible()
  const mine = log(page).getByRole("article", { name: "Your message" }).last()
  await expect(mine).toContainText("To Voltaire")
  // What comes next is for everybody again.
  await expect(page.getByRole("button", { name: "To everyone instead" })).toBeHidden()

  // Ferney still has those words, and says them once somebody asks it.
  await expect(page.getByText("Nobody asked me.")).toHaveCount(0)
  voltaire(quiet)
  await box(page).fill("And now both.")
  await box(page).press("Enter")
  await expect(said(page, "Ferney").getByText("Nobody asked me.")).toBeVisible()
  close()
})

test("agents are taken out and invited, and the topic changes", async ({ page, context }) => {
  const { voltaire, close } = await begun(page)
  await row(page, "Where shall we go").click()
  const other = await context.newPage()
  await other.goto(page.url())
  const dialog = await members(page)
  await dialog.getByRole("button", { name: "Remove Voltaire" }).click()
  await expect(dialog.getByText("Voltaire stops at once")).toBeVisible()
  await dialog.getByRole("button", { name: "Keep it here" }).click()
  await dialog.getByRole("button", { name: "Remove Voltaire" }).click()
  await dialog.getByRole("button", { name: "Remove Voltaire" }).click()
  await expect(dialog.getByRole("button", { name: "Invite Voltaire" })).toBeVisible()
  await expect(log(other).getByText("You took Voltaire out")).toBeVisible()
  // Alone with one, there is nobody to choose from.
  await expect(other.getByRole("button", { name: "Say it to somebody" })).toHaveCount(0)

  voltaire(say("Back again."))
  await dialog.getByRole("button", { name: "Invite Voltaire" }).click()
  await expect(dialog.getByRole("button", { name: "Remove Voltaire" })).toBeVisible()
  // The first time was when the room was new.
  await expect(log(other).getByText("You brought Voltaire in")).toHaveCount(2)
  await expect(said(other, "Voltaire").getByText("Back again.")).toBeVisible()

  await dialog.getByLabel("Topic").fill("Sunday")
  await dialog.getByRole("button", { name: "Rename" }).click()
  await expect(row(other, "Sunday")).toBeVisible()
  await expect(other.getByRole("heading", { name: "Sunday" })).toBeVisible()
  await expect(log(other).getByText("You changed the topic to “Sunday”")).toBeVisible()
  await dialog.getByRole("button", { name: "Close" }).click()
  await expect(dialog).toBeHidden()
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
  await expect(page.getByText("Stopped. They go on when you say something.")).toBeVisible()
  await expect(page.getByRole("button", { name: "Stop" })).toBeHidden()
  never.resolve()

  await about(page).click()
  await page.getByRole("button", { name: "Archive", exact: true }).click()
  await expect(row(page, "Sunday")).toHaveCount(0)
  await expect(page).not.toHaveURL(/rooms/)
  await row(page, "Archived rooms").click()
  await page.getByRole("main").getByRole("link", { name: "Sunday" }).click()
  await expect(page.getByText("Archived. It comes back")).toBeVisible()
  await expect(page.getByText("Too late.")).toHaveCount(0)

  await box(page).fill("Shall we walk, then?")
  await box(page).press("Enter")
  await expect(row(page, "Sunday")).toBeVisible()
  await expect(page.getByText("Archived. It comes back")).toBeHidden()
  await row(page, "Archived rooms").click()
  await expect(page.getByText("No room is archived.")).toBeVisible()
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
  await box(page).fill("What do we take along?")
  await box(page).press("Enter")
  await expect(said(page, "Voltaire").getByText("I bring bread.")).toBeVisible()
  const why = page.getByText("The quota at OpenRouter is used up.")
  await expect(why).toBeVisible()
  await expect(page.locator("footer").getByText("Ferney")).toBeVisible()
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
  await expect(addressed(page, "Voltaire")).toBeVisible()
  await expect(box(page)).toHaveValue("")
  await page.getByRole("button", { name: "To everyone instead" }).tap()
  await expect(addressed(page, "Voltaire")).toBeHidden()
  await about(page).tap()
  await expect(page.getByRole("button", { name: "Remove Ferney" })).toBeInViewport()
  await expect(page.getByRole("button", { name: "Archive", exact: true })).toBeInViewport()
  await page.getByRole("button", { name: "Close" }).tap()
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
