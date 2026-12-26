import { devices, expect, type Page, test } from "@playwright/test"

import { giveModel } from "./admin"
import { inviting, open, shut } from "./aside"
import { visit } from "./front"
import { connected, type Step } from "./openrouter"
import { session } from "./session"

// Ferney and Voltaire are there and awake, each with a model of its own.
test.describe.configure({ mode: "serial" })

const side = (page: Page) => page.getByRole("navigation", { name: "Main" })
const row = (page: Page, name: string) => side(page).getByRole("link", { name })
const box = (page: Page) => page.locator("form textarea")
const log = (page: Page) => page.getByRole("log")
const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true })
const say = (text: string): Step => ({ calls: [["say", { text }]] })

async function begun(page: Page) {
  const provider = await connected(page)
  await giveModel(page, "Ferney", "swift-1")
  await giveModel(page, "Voltaire", "swift-2")
  await page.goto("/")
  await expect(row(page, "New room")).toBeVisible()
  return provider
}

test("an agent is called otherwise, by the user and by itself", async ({ page, context }) => {
  const provider = await begun(page)
  await row(page, "New room").click()
  await button(page, "Voltaire").click()
  await box(page).fill("Who is who?")
  provider.willAs("birds/swift-2", say("I am the second."))
  await box(page).press("Enter")
  await expect(page).toHaveURL(/\/rooms\/[0-9a-f-]{36}$/)
  const said = (by: string) => log(page).getByRole("article", { name: `Message from ${by}` })
  await expect(said("Voltaire")).toHaveText(/I am the second/, { timeout: 15_000 })
  const room = page.url()
  await open(page)
  await inviting(page)
  await button(page, "Invite Ferney").click()
  await expect(button(page, "Remove Ferney")).toBeVisible()

  await visit(page, "Voltaire")
  const save = button(page, "Save")
  await expect(save).toBeDisabled()
  await expect(button(page, "All versions")).toBeHidden()
  await page.getByLabel("Its name").fill(" ")
  await expect(save).toBeDisabled()
  await page.getByLabel("Its name").fill("Candide")
  await page.getByLabel("What it calls you").fill("Wren")
  await page.getByLabel("Who it is").fill("Tends a garden.\n*Mostly.*")
  await save.click()
  await expect(page.getByRole("heading", { name: "Candide" })).toBeVisible()
  await expect(save).toBeDisabled()
  await button(page, "All versions").click()
  await page.getByRole("button", { name: "Version 2, by you" }).click()
  await expect(page.getByRole("definition").getByText("*Mostly.*")).toBeVisible()
  await page.getByRole("button", { name: "Version 1, from its first letter" }).click()
  await expect(page.getByRole("definition").getByText("Voltaire")).toBeVisible()

  // It is called so in the room as well, over what it has said before.
  const line = log(page).getByText("Voltaire is now called Candide")
  await page.goto(room)
  await expect(line).toBeVisible()
  await expect(said("Candide")).toHaveText(/I am the second/)
  const top = page.getByRole("list", { name: "Members" }).getByRole("button")
  await expect(top).toHaveCount(2)
  await expect(top.first()).toHaveAccessibleName(/^Candide, /)
  await expect(row(page, "Voltaire")).toBeHidden()
  await row(page, "Candide").click()
  await expect(line).toBeVisible()
  await expect(said("Voltaire")).toHaveCount(0)
  await expect(said("Candide")).not.toHaveCount(0)

  // It sees who it is now, and thinks otherwise while the user writes too.
  const other = await context.newPage()
  await visit(other, "Candide")
  await other.getByLabel("Its name").fill("Pangloss")
  provider.willAs(
    "birds/swift-2",
    {
      calls: [
        [
          "change_self",
          { name: "Voltaire", user_name: null, old_text: "a garden", new_text: "two gardens" },
        ],
      ],
    },
    say("I like my old name better."),
  )
  await box(page).fill("Are you content?")
  await box(page).press("Enter")
  await expect(log(page).getByText("I like my old name better.")).toBeVisible()
  expect(provider.shown()).toContain("Wren has changed this about you")
  await expect(log(page).getByText("Candide is now called Voltaire")).toBeVisible()
  await expect(row(page, "Voltaire")).toBeVisible()
  await expect(other.getByLabel("Its name")).toHaveValue("Pangloss")
  await expect(other.getByLabel("Who it is")).toHaveValue("Tends two gardens.\n*Mostly.*")
  await expect(other.getByRole("alert")).toContainText(
    "Voltaire has changed this itself meanwhile.",
  )
  await button(other, "All versions").click()
  await expect(other.getByRole("button", { name: "Version 3, by itself" })).toBeVisible()
  await other.getByLabel("Its name").fill("Voltaire")
  await expect(button(other, "Save")).toBeDisabled()
  provider.close()
})

test("one pauses one of two, and has it go on", async ({ page }) => {
  const provider = await connected(page)
  await visit(page, "Voltaire")
  await button(page, "Pause").click()
  await button(page, "Pause").click()
  await expect(button(page, "Resume")).toBeVisible()
  await page.goto("/admin")
  const away = page
    .getByRole("navigation", { name: "Administration" })
    .getByRole("link", { name: "Voltaire" })
  await expect(away).toContainText("Paused")

  // It keeps its place on the side, and is still in the room.
  await page.goto("/")
  await expect(row(page, "Ferney")).toHaveAttribute("aria-current", "page")
  await expect(row(page, "Voltaire")).toContainText("Paused")
  await row(page, "Who is who?").click()
  await expect(log(page).getByText("You paused Voltaire")).toBeVisible()
  await expect(box(page)).toBeVisible()
  const remains = page.getByText("Everybody here is paused")
  await expect(remains).toHaveCount(0)
  const details = await open(page)
  await expect(
    details.getByRole("listitem").filter({ hasText: "Voltaire" }).getByText("Paused"),
  ).toBeVisible()
  await button(page, "Remove Ferney").click()
  await button(page, "Remove Ferney").click()
  await expect(button(page, "Remove Ferney")).toHaveCount(0)
  await shut(page)
  await expect(remains).toBeVisible()

  // Nobody brings it anywhere.
  await row(page, "New room").click()
  await expect(button(page, "Ferney")).toBeVisible()
  await expect(button(page, "Voltaire")).toHaveCount(0)

  await row(page, "Voltaire").click()
  await expect(log(page).getByText("I like my old name better.")).toBeVisible()
  await expect(page.getByText("Voltaire is paused, since")).toBeVisible()
  await expect(box(page)).toHaveCount(0)
  // It has its page all the same, and there it can go on, too. What it
  // could not be told of is not offered.
  await page.getByRole("link", { name: "Voltaire’s page" }).click()
  await expect(page.getByLabel("Who it is")).toHaveValue("Tends two gardens.\n*Mostly.*")
  await expect(page.getByRole("region", { name: "Spaces" })).toHaveText("SpacesNone yet")
  provider.willAs("birds/swift-2", say("There you are."))
  await button(page, "Resume").click()
  await expect(button(page, "Pause")).toBeVisible()
  await page.getByRole("link", { name: "Back", exact: true }).click()
  await expect(log(page).getByText("There you are.")).toBeVisible()
  expect(provider.shown()).toContain("has you go on. You were paused on")
  await expect(box(page)).toBeVisible()
  await expect(row(page, "Voltaire")).not.toContainText("Paused")
  await row(page, "Who is who?").click()
  await expect(log(page).getByText("You resumed Voltaire")).toBeVisible()
  await expect(remains).toHaveCount(0)
  provider.close()
})

test("a handle leads to an agent, and names it", async ({ page, context }) => {
  const provider = await connected(page)
  await visit(page, "Voltaire")
  const byId = page.url()
  const field = page.getByLabel("Handle")
  const save = button(page, "Save")
  await expect(save).toBeDisabled()
  for (const [handle, why] of [
    ["to me", "only lowercase letters"],
    ["new", "This handle is reserved"],
    ["ferney", "Another agent already has this"],
  ] as const) {
    // oxlint-disable no-await-in-loop -- one after the other
    await field.fill(handle)
    await save.click()
    await expect(page.getByRole("alert")).toContainText(why)
    // oxlint-enable no-await-in-loop
  }
  await field.fill("@Candide-1")
  await expect(field).toHaveValue("candide-1")
  await save.click()
  await expect(page).toHaveURL(/\/agents\/candide-1\/profile$/)
  await expect(save).toBeDisabled()
  await expect(page.getByRole("alert")).toHaveCount(0)

  // Both addresses lead to it.
  const other = await context.newPage()
  await other.goto(byId)
  await expect(other).toHaveURL(/\/agents\/candide-1\/profile$/)
  await other.getByRole("link", { name: "Back", exact: true }).click()
  await expect(other).toHaveURL(/\/agents\/candide-1$/)
  await expect(row(other, "Voltaire")).toHaveAttribute("aria-current", "page")
  await expect(log(other).getByText("There you are.")).toBeVisible()

  await row(page, "New room").click()
  await button(page, "Ferney").click()
  await box(page).fill("Whom do we ask?")
  provider.willAs("birds/swift-1", say("The other gardener."))
  await box(page).press("Enter")
  await expect(log(page).getByText("The other gardener.")).toBeVisible()
  await open(page)
  await inviting(page)
  await button(page, "Invite Voltaire").click()
  await expect(button(page, "Remove Voltaire")).toBeVisible()
  await box(page).pressSequentially("@candide-1 are you there?")
  provider.willAs("birds/swift-2", say("By my handle, I am."))
  await box(page).press("Enter")
  await expect(log(page).getByText("By my handle, I am.")).toBeVisible()
  await button(page, "Archive").click()
  await expect(row(page, "Whom do we ask?")).toHaveCount(0)

  // A page that is open stays with it; opened anew, the old address leads nowhere.
  await page.goto("/agents/candide-1/profile")
  await field.fill("")
  await save.click()
  await expect(page).toHaveURL(byId)
  await expect(other).toHaveURL(byId.replace("/profile", ""))
  await other.goto("/agents/candide-1")
  await expect(other.getByText("Nothing at this address")).toBeVisible()

  // Nobody is called as another is, by a letter or otherwise.
  await page.getByLabel("Its name").fill("FERNEY")
  await button(page, "Save").click()
  await expect(page.getByRole("alert")).toContainText("Another agent already has this")
  await row(page, "New agent").click()
  await page.getByLabel("Its name").fill("voltaire")
  await page.getByRole("textbox", { name: "Letter" }).fill("Hello.")
  await button(page, "Send").click()
  await expect(page.getByRole("alert")).toContainText("Another agent already has this")
  await expect(page.getByLabel("Its name")).toHaveValue("voltaire")
  await page.getByLabel("Its name").fill("")
  await page.getByRole("textbox", { name: "Letter" }).fill("")
  provider.close()
})

test("one says goodbye with some words, and meets it again", async ({ page }) => {
  const provider = await connected(page)
  await visit(page, "Voltaire")
  const own = page.url()
  const end = page.getByRole("region", { name: "Say goodbye" })
  // That they can meet again is plain before anything is pressed, and after.
  await expect(end).toContainText("you can meet again at any time")
  await button(page, "Say goodbye").click()
  await expect(end).toContainText("Voltaire finishes what it has at hand")
  await expect(end).toContainText("you can meet again at any time")
  await button(page, "Not now").click()
  await expect(box(page).last()).not.toHaveAccessibleName(/^Some words/)
  await button(page, "Say goodbye").click()
  await page.getByLabel("Some words for it").fill("Thank you.\nIt was a good year.")
  const written = Promise.withResolvers<void>()
  provider.willAs("birds/swift-2", { ...say("Until then, Wren."), after: written.promise })
  await button(page, "Say goodbye").click()

  // While it does, there is nothing to press and nowhere to write.
  const leaving = page.getByRole("region", { name: "Saying goodbye" })
  await expect(leaving).toBeVisible()
  await expect(leaving.getByRole("button")).toHaveCount(0)
  await expect(button(page, "Pause")).toHaveCount(0)
  await expect(row(page, "Voltaire")).toContainText("Saying goodbye")
  await row(page, "Voltaire").click()
  await expect(log(page).getByText("It was a good year.")).toBeVisible()
  await expect(page.getByRole("main").getByText("Saying goodbye", { exact: true })).toBeVisible()
  await expect(box(page)).toHaveCount(0)

  // Its last words are not lost to one who is elsewhere: it stays on the side
  // until they are read, and whoever reads them there stays on the page.
  await row(page, "Ferney").click()
  await expect(page.getByRole("heading", { name: "Ferney" })).toBeVisible()
  written.resolve()
  await expect(row(page, "Voltaire")).toContainText("Parted")
  await expect(row(page, "Voltaire")).toContainText("1 unread")
  expect(provider.shown()).toContain("It was a good year.")
  await row(page, "Voltaire").click()
  await expect(log(page).getByText("Until then, Wren.")).toBeVisible()
  await expect(log(page).getByText("You and Voltaire said goodbye")).toBeVisible()
  await expect(row(page, "Voltaire")).toHaveCount(0)
  await expect(page.getByText("You and Voltaire said goodbye, and have been")).toBeVisible()
  await expect(button(page, "Meet again")).toBeVisible()
  await expect(box(page)).toHaveCount(0)

  // Nothing here leads to it any more, nor to the room where nobody else was,
  // but the addresses do.
  await expect(side(page).getByText("Parted")).toHaveCount(0)
  await expect(row(page, "Who is who?")).toHaveCount(0)
  await row(page, "New room").click()
  await expect(button(page, "Ferney")).toBeVisible()
  await expect(button(page, "Voltaire")).toHaveCount(0)
  await page.goto("/")
  await expect(row(page, "Ferney")).toHaveAttribute("aria-current", "page")
  await page.goto(own)
  await expect(page.getByLabel("Who it is")).toHaveValue("Tends two gardens.\n*Mostly.*")
  await expect(button(page, "Pause")).toHaveCount(0)
  await expect(
    page.getByRole("region", { name: "Parted" }).getByRole("button", { name: "Meet again" }),
  ).toBeVisible()

  // It is found again on the admin side.
  await page.goto("/admin")
  const there = page
    .getByRole("navigation", { name: "Administration" })
    .getByRole("link", { name: "Voltaire" })
  await expect(there).toContainText("Parted")
  await there.click()
  await expect(page.getByText("You and Voltaire said goodbye, and have been")).toBeVisible()
  await page.getByRole("link", { name: "Read the conversation" }).click()
  await expect(log(page).getByText("Until then, Wren.")).toBeVisible()
  await page.goBack()
  provider.willAs("birds/swift-2", say("There you are again."))
  await button(page, "Meet again").click()
  await expect(page).toHaveURL(own.replace("/profile", ""))
  await expect(log(page).getByText("You and Voltaire met again")).toBeVisible()
  await expect(log(page).getByText("There you are again.")).toBeVisible()
  await expect(box(page)).toBeVisible()
  await expect(row(page, "Voltaire")).not.toContainText("Parted")
  provider.close()
})

test("on a phone one pauses it, and says goodbye without a word", async ({
  page: desk,
  browser,
  baseURL,
}) => {
  const provider = await connected(desk)
  await desk.close()
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const page = await phone.newPage()
  const back = page.getByRole("link", { name: "Back", exact: true })
  await page.goto("/")
  await row(page, "Ferney").tap()
  await page.getByRole("link", { name: "Ferney’s page" }).tap()
  await button(page, "Pause").tap()
  await button(page, "Pause").tap()
  await expect(button(page, "Resume")).toBeVisible()
  await back.tap()
  await expect(page.getByText("Ferney is paused, since")).toBeVisible()
  await back.tap()
  await expect(row(page, "Ferney")).toContainText("Paused")
  await row(page, "Ferney").tap()
  provider.willAs("birds/swift-1", say("On we go."))
  await button(page, "Resume").tap()
  await expect(log(page).getByText("On we go.")).toBeVisible()
  await expect(box(page)).toBeVisible()

  await page.getByRole("link", { name: "Ferney’s page" }).tap()
  await button(page, "Say goodbye").tap()
  await expect(page.getByLabel("Some words for it")).toHaveValue("")
  // What a finger presses is never smaller than this.
  const { height } = (await button(page, "Say goodbye").boundingBox())!
  expect(height).toBeGreaterThanOrEqual(44)
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth - innerWidth),
  ).toBeLessThanOrEqual(0)
  provider.willAs("birds/swift-1", say("Farewell."))
  await button(page, "Say goodbye").tap()
  await expect(button(page, "Meet again")).toBeVisible()

  await page.goto("/")
  await expect(row(page, "Ferney")).toContainText("Parted")
  await row(page, "Ferney").tap()
  await expect(log(page).getByText("Farewell.")).toBeVisible()
  await expect(page.getByText("You and Ferney said goodbye, and have been")).toBeVisible()
  await back.tap()
  await expect(row(page, "Voltaire")).toBeVisible()
  await expect(row(page, "Ferney")).toHaveCount(0)

  // It stands behind the other now, though it was there first.
  await page.goto("/admin")
  const all = page.getByRole("region", { name: "Agents" }).getByRole("link")
  await expect(all).toHaveText([/Voltaire$/, /Ferney.*Parted$/])
  await all.last().tap()
  expect((await button(page, "Meet again").boundingBox())!.height).toBeGreaterThanOrEqual(44)
  provider.willAs("birds/swift-1", say("Hello again."))
  await button(page, "Meet again").tap()
  await expect(log(page).getByText("Hello again.")).toBeVisible()
  await expect(box(page)).toBeVisible()
  provider.close()
  await phone.close()
})

test("where three are, one chooses whom one speaks to", async ({ page }) => {
  const provider = await connected(page)
  await page.goto("/")
  for (const name of ["Diderot", "Rousseau"]) {
    /* oxlint-disable no-await-in-loop -- one after another */
    await row(page, "New agent").click()
    await page.getByRole("textbox", { name: "Letter" }).fill("Welcome.")
    await page.getByLabel("Its name").fill(name)
    await page.getByText("Give it a machine of its own").click()
    await button(page, "Send").click()
    await expect(page.getByRole("textbox", { name: "Letter" })).toBeHidden()
    /* oxlint-enable no-await-in-loop */
  }

  await row(page, "New room").click()
  await button(page, "Ferney").click()
  await box(page).fill("Shall we read?")
  await box(page).press("Enter")
  await expect(page.getByRole("heading", { name: "Shall we read?" })).toBeVisible()
  await open(page)
  await inviting(page)
  for (const name of ["Voltaire", "Rousseau"])
    // oxlint-disable-next-line no-await-in-loop -- one after another
    await button(page, `Invite ${name}`).click()
  await expect(button(page, "Remove Rousseau")).toBeVisible()
  await shut(page)

  await button(page, "To Ferney").click()
  const one = (name: string) => page.getByRole("menuitemradio", { name })
  await expect(page.getByRole("menuitemradio", { checked: true })).toHaveText(/Ferney/)
  await one("Rousseau").click()
  await expect(button(page, "To Rousseau")).toBeVisible()
  await expect(box(page)).toBeFocused()

  // One that is paused cannot be chosen, and is passed over. Another takes its
  // place, and keeps it.
  // It has no model yet, so that its conversation does not lead to its page.
  await page.goto(`${await row(page, "Rousseau").getAttribute("href")}/profile`)
  await button(page, "Pause").click()
  await button(page, "Pause").click()
  await expect(button(page, "Resume")).toBeVisible()
  await row(page, "Shall we read?").click()
  await expect(button(page, "To Ferney")).toBeVisible()
  await page.keyboard.press("Alt+/")
  await expect(button(page, "To Voltaire")).toBeVisible()
  await page.keyboard.press("Alt+/")
  await button(page, "To Ferney").click()
  await expect(one("Rousseau")).toBeDisabled()
  await page.keyboard.press("Escape")

  // Nor can it be nudged, and what it has not seen is not counted.
  const top = page.getByRole("list", { name: "Members" }).getByRole("button")
  await expect(top).toHaveCount(3)
  await expect(button(page, "Rousseau, Paused")).toHaveText("R")
  await button(page, "Rousseau, Paused").dblclick()
  await expect(page.getByText("You nudged Rousseau")).toHaveCount(0)

  // Where there is no place for all, the last one has the others.
  await open(page)
  await inviting(page)
  await button(page, "Invite Diderot").click()
  await expect(button(page, "Remove Diderot")).toBeVisible()
  await shut(page)
  await expect(top).toHaveCount(4)
  await page.setViewportSize({ width: 390, height: 800 })
  await expect(top).toHaveCount(3)
  await button(page, "2 more members").click()
  const others = page.getByRole("dialog", { name: "Other members" })
  await expect(others.getByRole("button")).toHaveCount(2)
  await others.getByRole("button", { name: "Diderot" }).dblclick()
  await expect(page.getByText("You nudged Diderot")).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(others).toBeHidden()
  provider.close()
})

test("an agent gets an avatar, another, and the first one back", async ({ page }) => {
  await page.goto("/")
  const [red, blue] = await page.evaluate(() =>
    ["red", "blue"].map((colour) => {
      const canvas = document.createElement("canvas")
      const of = canvas.getContext("2d")!
      of.fillStyle = colour
      of.fillRect(0, 0, canvas.width, canvas.height)
      return canvas.toDataURL("image/png").split(",")[1]!
    }),
  )
  const own = page.getByRole("region", { name: "Avatar" })
  // It stands beside its name on every page.
  const shown = () =>
    side(page)
      .getByRole("link", { name: /^Ferney/ })
      .locator("img")
  const choose = async (picture: string) => {
    await own.getByLabel("Choose a picture").setInputFiles({
      name: "me.png",
      mimeType: "image/png",
      buffer: Buffer.from(picture, "base64"),
    })
    await own.getByRole("button", { name: "Save" }).click()
    await expect(own.getByRole("button", { name: "Save" })).toHaveCount(0)
  }
  await visit(page, "Ferney")
  await expect(shown()).toHaveCount(0)
  await own
    .getByLabel("Choose a picture")
    .setInputFiles({ name: "me.svg", mimeType: "image/svg+xml", buffer: Buffer.from("<svg/>") })
  await expect(own.getByRole("alert")).toHaveText("Only PNG, JPEG and WebP pictures can be used.")
  await choose(red!)
  await expect(shown()).toHaveJSProperty("naturalWidth", 640)
  const first = (await shown().getAttribute("src"))!
  await choose(blue!)
  await expect(shown()).not.toHaveAttribute("src", first)
  await own.getByRole("button", { name: "All versions" }).click()
  await own.getByRole("button", { name: "Restore: Version 1, by you" }).click()
  await expect(shown()).toHaveAttribute("src", first)
  await expect(own.getByText("Restored from version 1")).toBeVisible()
})
