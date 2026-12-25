import { devices, expect, type Page, test } from "@playwright/test"

import { administer, giveModel } from "./admin"
import { connected, openRouter } from "./openrouter"
import { session } from "./session"

// There is one list of backups in the core, and Ferney and Voltaire are there.
test.describe.configure({ mode: "serial" })

const list = (page: Page) => page.getByRole("region", { name: "Backup models" })
const rows = (page: Page) => list(page).getByRole("listitem")
const adder = (page: Page) => list(page).getByRole("combobox", { name: "Add a backup" })
const press = (page: Page, name: string) => list(page).getByRole("button", { name, exact: true })
const conversation = (page: Page) => page.getByRole("log")

/** Another server, with models of its own. Before one of them is taken into a list it
 * is asked to call a tool. */
async function nest(page: Page) {
  const server = await openRouter(["wren-1", "wren-2"])
  await page.goto("/admin/models")
  const form = page.getByRole("group", { name: "OpenAI-compatible API" })
  await form.getByRole("button", { name: "Connect" }).click()
  await form.getByLabel("Provider name").fill("The nest")
  await form.getByLabel("API address").fill(`${server.url}/v1`)
  await form.getByRole("button", { name: "Connect" }).click()
  await expect(page.getByRole("group", { name: "The nest" })).toBeVisible()
  return server
}
const tried = { calls: [["ready", {}]] as [string, object][] }

async function add(page: Page, name: string) {
  await adder(page).click()
  await page.getByRole("option", { name, exact: true }).click()
  await expect(rows(page).filter({ hasText: name })).toBeVisible()
}

async function write(page: Page, text: string) {
  await page.goto("/")
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await page.getByRole("textbox").fill(text)
  await page.getByRole("textbox").press("Enter")
}

let other: Awaited<ReturnType<typeof openRouter>>
test.afterAll(() => other?.close())

test("backups are listed, moved and taken out, with the keys too", async ({ page }) => {
  const main = await connected(page)
  other = await nest(page)
  await expect(list(page).getByText("Their conversations then go to that provider")).toBeVisible()
  await expect(rows(page)).toHaveCount(0)

  // The one that is asked first anyway is not there to choose.
  await adder(page).click()
  await expect(page.getByRole("option")).toHaveText(["swift-2", "wren-1", "wren-2"])
  await page.keyboard.press("Escape")
  await add(page, "swift-2")
  await expect(adder(page)).toHaveValue("")
  // One that calls no tools is not taken.
  await adder(page).fill("wren-1")
  await page.getByRole("option", { name: "wren-1", exact: true }).click()
  await expect(list(page).getByText("This model did not call a tool")).toBeVisible()
  await expect(rows(page)).toHaveCount(1)
  other.will(tried, tried)
  await add(page, "wren-1")
  await add(page, "wren-2")
  await expect(rows(page)).toHaveText([/swift-2OpenRouter/, /wren-1The nest/, /wren-2The nest/])
  await expect(press(page, "Move swift-2 up")).toBeDisabled()
  await expect(press(page, "Move wren-2 down")).toBeDisabled()

  await press(page, "Move wren-2 up").focus()
  await page.keyboard.press("Enter")
  await expect(list(page).getByRole("status")).toHaveText("wren-2 is now 2 of 3")
  await expect(press(page, "Move wren-2 up")).toBeFocused()
  await page.keyboard.press("Enter")
  await expect(list(page).getByRole("status")).toHaveText("wren-2 is now 1 of 3")
  // It can go no further up, so that the hand is on the way back.
  await expect(press(page, "Move wren-2 down")).toBeFocused()
  await expect(rows(page)).toHaveText([/wren-2/, /swift-2/, /wren-1/])
  await page.reload()
  await expect(rows(page)).toHaveText([/wren-2/, /swift-2/, /wren-1/])

  await press(page, "Remove swift-2").focus()
  await page.keyboard.press("Enter")
  await expect(rows(page)).toHaveText([/wren-2/, /wren-1/])
  await expect(list(page).getByRole("status")).toHaveText("swift-2 was removed")
  await expect(press(page, "Remove wren-1")).toBeFocused()
  main.close()
})

test("an agent has those of all, its own, or none", async ({ page }) => {
  const main = await connected(page)
  await administer(page, "Voltaire")
  const way = (name: string) => list(page).getByRole("button", { name, exact: true })
  await expect(way("Same for all")).toHaveAttribute("aria-pressed", "true")
  await expect(list(page).getByText("wren-2, wren-1")).toBeVisible()

  // Its own begins as that of all, and is no longer that.
  await way("Its own").click()
  await expect(rows(page)).toHaveText([/wren-2/, /wren-1/])
  await press(page, "Remove wren-2").click()
  await expect(rows(page)).toHaveText([/wren-1/])
  await add(page, "swift-1") // its own model is swift-2
  await page.reload()
  await expect(way("Its own")).toHaveAttribute("aria-pressed", "true")
  await expect(rows(page)).toHaveText([/wren-1/, /swift-1/])

  await way("None").click()
  await expect(rows(page)).toHaveCount(0)
  await expect(adder(page)).toHaveCount(0)
  await page.reload()
  await expect(way("None")).toHaveAttribute("aria-pressed", "true")
  await way("Its own").click()
  await expect(adder(page)).toBeVisible()
  await way("Same for all").click()
  await expect(list(page).getByText("wren-2, wren-1")).toBeVisible()
  await page.reload()
  await expect(way("Same for all")).toHaveAttribute("aria-pressed", "true")
  main.close()
})

test("a backup answers when the key is refused, and one is told so", async ({ page }) => {
  const main = await connected(page)
  await giveModel(page, "Ferney", "Default (swift-1)")
  main.will({ status: 401, message: "This key was revoked" })
  other.will({ calls: [["say", { text: "Wrens are small." }]] })
  await write(page, "What are wrens?")
  await expect(conversation(page).getByText("Wrens are small.")).toBeVisible()
  const line = page.getByText(
    "OpenRouter did not accept this API key. birds/swift-1 can’t be used, so The nest · birds/wren-2 is used for now.",
  )
  await expect(line).toBeVisible()
  await expect(page.getByRole("button", { name: "Try again" })).toHaveCount(0)
  await page.reload()
  await expect(line).toBeVisible()

  await page.getByRole("main").getByRole("link", { name: "Models", exact: true }).click()
  await expect(page).toHaveURL(/\/admin\/models$/)
  await expect(page.getByText(/^Access refused, not asked again until/)).toBeVisible()
  await expect(rows(page)).toHaveText([/In use now/, /wren-1/])
  await expect(list(page).getByText("In use now")).toHaveCount(1)

  await administer(page, "Ferney")
  await page.getByRole("link", { name: "Timeline" }).click()
  const wake = page.getByRole("main").getByRole("region").first()
  await expect(wake.getByText("The nest · birds/wren-2").first()).toBeVisible()
  await expect(
    wake.getByText("instead of OpenRouter · birds/swift-1 (Access refused)").first(),
  ).toBeVisible()

  // Connected again it is asked first again, and the line is gone.
  main.close()
  const again = await connected(page)
  await page.goto("/")
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await expect(conversation(page).getByText("Wrens are small.")).toBeVisible()
  await expect(line).toHaveCount(0)
  again.will({ calls: [["say", { text: "I am back." }]] })
  await write(page, "And you?")
  await expect(conversation(page).getByText("I am back.")).toBeVisible()
  await expect(line).toHaveCount(0)
  again.close()
})

test("when none of them can be asked it is told of the first", async ({ page }) => {
  const main = await connected(page)
  main.will({ status: 402, message: "No credits left" })
  other.will({ status: 401, message: "Not you" })
  await write(page, "Are you there?")
  await expect(page.getByText("The quota at OpenRouter is used up.")).toBeVisible()
  await expect(page.getByText("No credits left")).toBeVisible()
  await expect(page.getByText("Not you")).toHaveCount(0)
  await expect(page.getByText("is used for now")).toHaveCount(0)

  other.will({ calls: [["say", { text: "Now I am." }]] })
  main.will({ status: 402, message: "No credits left" })
  await page.getByRole("button", { name: "Try again" }).click()
  await expect(conversation(page).getByText("Now I am.")).toBeVisible()
  await expect(page.getByText(/so The nest · birds\/wren-2 is used for now\.$/)).toBeVisible()
  main.close()
})

test("on a phone too, and a provider takes its models along when it goes", async ({
  browser,
  baseURL,
}) => {
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const page = await phone.newPage()
  await page.goto("/admin/models")
  await press(page, "Move wren-1 up").tap()
  await expect(rows(page)).toHaveText([/wren-1/, /wren-2/])
  const box = (await press(page, "Remove wren-1").boundingBox())!
  expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(412)

  const row = page.getByRole("group", { name: "The nest" })
  await row.getByRole("button", { name: "Disconnect" }).tap()
  await row.getByRole("button", { name: "Disconnect The nest" }).tap()
  await expect(row).toHaveCount(0)
  await expect(rows(page)).toHaveCount(0)
  await phone.close()
})
