import { devices, expect, type Page, test } from "@playwright/test"

import { administer, giveModel, modelsFor } from "./admin"
import { connected, openRouter } from "./openrouter"
import { session } from "./session"

// There is one set of lists in the core, and Ferney and Voltaire are there.
test.describe.configure({ mode: "serial" })

const conversation = (page: Page) => page.getByRole("log")
const chat = (page: Page) => modelsFor(page, "Conversations")
const quiet = (page: Page) => page.getByText(/ can’t be used \(/)

/** Another server, with models of its own. Before one of them is taken into a list it
 * is asked to call a tool. */
async function nest(page: Page) {
  const server = await openRouter(["wren-1", "wren-2"])
  await page.goto("/admin/providers")
  const form = page.getByRole("group", { name: "OpenAI-compatible API" })
  await form.getByRole("button", { name: "Connect" }).click()
  await form.getByLabel("Provider name").fill("The nest")
  await form.getByLabel("API address").fill(`${server.url}/v1`)
  await form.getByRole("button", { name: "Connect" }).click()
  await expect(page.getByRole("group", { name: "The nest" })).toBeVisible()
  return server
}
const tried = { calls: [["ready", {}]] as [string, object][] }

async function write(page: Page, text: string) {
  await page.goto("/")
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await page.getByRole("textbox").fill(text)
  await page.getByRole("textbox").press("Enter")
}

/** Drags a row by its handle to the middle of another and a little beyond. */
async function drag(page: Page, from: number, to: number) {
  const { rows } = chat(page)
  const grip = (await rows.nth(from).locator("[data-grip]").boundingBox())!
  const over = (await rows.nth(to).boundingBox())!
  const x = grip.x + grip.width / 2
  await page.mouse.move(x, grip.y + grip.height / 2)
  await page.mouse.down()
  const y = over.y + over.height / 2 + (to > from ? 4 : -4)
  await page.mouse.move(x, y, { steps: 8 })
  return { drop: () => page.mouse.up() }
}

let other: Awaited<ReturnType<typeof openRouter>>
test.afterAll(() => other?.close())

test("models are added, moved and taken out, with the keys and by hand", async ({ page }) => {
  const first = await connected(page)
  other = await nest(page)
  await page.goto("/admin/models")
  const { list, rows, adder, add, press } = chat(page)
  await expect(list.getByText("goes on to the next when one can’t be used")).toBeVisible()
  await expect(rows).toHaveText([/swift-1OpenRouter/])

  // One that is in the list already is not there to choose.
  await adder.click()
  await expect(page.getByRole("option")).toHaveText(["swift-2", "wren-1", "wren-2"])
  await page.keyboard.press("Escape")
  // One that calls no tools is not taken.
  await adder.fill("wren-1")
  await page.getByRole("option", { name: "wren-1", exact: true }).click()
  await expect(list.getByText("This model did not call a tool")).toBeVisible()
  await expect(rows).toHaveCount(1)
  other.will(tried, tried)
  await add("wren-1")
  await expect(list.getByRole("status")).toHaveText("wren-1 was added")
  await expect(adder).toHaveValue("")
  await add("wren-2")
  await expect(rows).toHaveText([/swift-1OpenRouter/, /wren-1The nest/, /wren-2The nest/])
  await expect(press("Move swift-1 up")).toBeDisabled()
  await expect(press("Move wren-2 down")).toBeDisabled()

  await press("Move wren-2 up").focus()
  await page.keyboard.press("Enter")
  await expect(list.getByRole("status")).toHaveText("wren-2 is now 2 of 3")
  await expect(press("Move wren-2 up")).toBeFocused()
  await page.keyboard.press("Enter")
  await expect(list.getByRole("status")).toHaveText("wren-2 is now 1 of 3")
  // It can go no further up, so that the hand is on the way back.
  await expect(press("Move wren-2 down")).toBeFocused()
  await expect(rows).toHaveText([/wren-2/, /swift-1/, /wren-1/])

  // What is seen follows the pointer, and is kept once it lets go.
  const top = async (name: string) => (await rows.filter({ hasText: name }).boundingBox())!.y
  const { drop } = await drag(page, 0, 2)
  expect(await top("wren-2")).toBeGreaterThan(await top("wren-1"))
  await drop()
  await expect(list.getByRole("status")).toHaveText("wren-2 is now 3 of 3")
  await expect(rows).toHaveText([/swift-1/, /wren-1/, /wren-2/])
  await (await drag(page, 2, 1)).drop()
  await expect(rows).toHaveText([/swift-1/, /wren-2/, /wren-1/])
  await page.reload()
  await expect(rows).toHaveText([/swift-1/, /wren-2/, /wren-1/])

  await press("Remove wren-1").focus()
  await page.keyboard.press("Enter")
  await expect(rows).toHaveText([/swift-1/, /wren-2/])
  await expect(list.getByRole("status")).toHaveText("wren-1 was removed")
  await expect(press("Remove wren-2")).toBeFocused()
  first.close()
})

test("an agent has the default models, or its own", async ({ page }) => {
  const first = await connected(page)
  await page.goto("/admin/models")
  other.will(tried)
  await chat(page).add("wren-2")
  await giveModel(page, "Voltaire")
  const { list, rows, add, press } = chat(page)
  await expect(list.getByText("swift-1, wren-2")).toBeVisible()

  // Its own begin as the default ones, and are no longer those.
  await press("Its own").click()
  await expect(rows).toHaveText([/swift-1/, /wren-2/])
  await press("Remove swift-1").click()
  await expect(rows).toHaveText([/wren-2/])
  await add("swift-2")
  await press("Move swift-2 up").click()
  await expect(rows).toHaveText([/swift-2/, /wren-2/])
  await page.reload()
  await expect(press("Its own")).toHaveAttribute("aria-pressed", "true")
  await expect(rows).toHaveText([/swift-2/, /wren-2/])
  await page.goto("/admin/models")
  await expect(rows).toHaveText([/swift-1/, /wren-2/])

  await administer(page, "Voltaire")
  await press("Default").click()
  await expect(list.getByText("swift-1, wren-2")).toBeVisible()
  await expect(rows).toHaveCount(0)

  // The same with what searches, where a list of its own may be empty.
  const search = modelsFor(page, "Web search")
  await expect(search.list.getByText("Agents search with the first model")).toBeVisible()
  await search.press("Its own").click()
  await search.add("swift-2")
  await page.reload()
  await expect(search.rows).toHaveText([/swift-2OpenRouter/])
  await search.press("Default").click()
  await expect(search.rows).toHaveCount(0)
  await giveModel(page, "Voltaire", "swift-2") // as the tests after these know it
  first.close()
})

test("a model thinks as hard as its place in a list says", async ({ page }) => {
  const first = await connected(page)
  await giveModel(page, "Ferney")
  await page.goto("/admin/models")
  other.will(tried)
  const { list, rows, add, press } = chat(page)
  await press("Effort of swift-1 Model default").click()
  await expect(page.getByRole("menuitemradio")).toHaveText(["Model default", "low", "high", "max"])
  await page.getByRole("menuitemradio", { name: "max" }).click()
  await expect(list.getByRole("status")).toHaveText("The effort of swift-1 is now: max")
  // Whatever happens to the others, it stays with it.
  await add("wren-2")
  await press("Move wren-2 up").click()
  await expect(rows).toHaveText([/wren-2.*Model default/, /swift-1.*max/])
  await press("Move swift-1 up").click()
  await page.reload()
  await expect(rows).toHaveText([/swift-1.*max/, /wren-2.*Model default/])

  first.will({ calls: [["say", { text: "With all my might." }]] })
  await write(page, "How hard do you think?")
  await expect(conversation(page).getByText("With all my might.")).toBeVisible()
  expect(first.efforts).toContain("max")
  await administer(page, "Ferney")
  await page.getByRole("link", { name: "Timeline" }).click()
  const wake = page.getByRole("main").getByRole("region").first()
  await expect(wake.getByText("OpenRouter · birds/swift-1 · max").first()).toBeVisible()
  first.close()
})

test("the next one answers when the key is refused, and one line says so", async ({ page }) => {
  const first = await connected(page)
  await giveModel(page, "Ferney")
  await page.goto("/admin/models")
  other.will(tried)
  await chat(page).add("wren-2")
  first.will({ status: 401, message: "This key was revoked" })
  other.will({ calls: [["say", { text: "Wrens are small." }]] })
  await write(page, "What are wrens?")
  await expect(conversation(page).getByText("Wrens are small.")).toBeVisible()
  const line = conversation(page).getByText(
    "swift-1 can’t be used (Access refused). wren-2 answers instead.",
  )
  await expect(line).toBeVisible()
  await expect(quiet(page)).toHaveCount(1)
  await expect(page.getByRole("button", { name: "Try again" })).toHaveCount(0)
  // It is not said again.
  other.will({ calls: [["say", { text: "And brown." }]] })
  await write(page, "And what else?")
  await expect(conversation(page).getByText("And brown.")).toBeVisible()
  await page.reload()
  await expect(conversation(page).getByText("And brown.")).toBeVisible()
  await expect(quiet(page)).toHaveCount(1)

  await page.goto("/admin/models")
  const { rows } = chat(page)
  await expect(rows).toHaveText([/Access refused, not asked again until/, /In use now/])
  await page.goto("/admin/providers")
  const service = page.getByRole("group", { name: "OpenRouter" })
  await expect(service.getByText(/^Access refused, not asked again until/)).toBeVisible()

  await administer(page, "Ferney")
  await page.getByRole("link", { name: "Timeline" }).click()
  const wake = page.getByRole("main").getByRole("region").first()
  await expect(wake.getByText("The nest · birds/wren-2").first()).toBeVisible()
  await expect(
    wake.getByText("instead of OpenRouter · birds/swift-1 (Access refused)").first(),
  ).toBeVisible()

  // With another key it is asked first again. What happened stays where it did.
  first.close()
  const again = await connected(page)
  again.will({ calls: [["say", { text: "I am back." }]] })
  await write(page, "And you?")
  await expect(conversation(page).getByText("I am back.")).toBeVisible()
  await expect(quiet(page)).toHaveCount(1)
  again.close()
})

test("when none of them can be asked it is told of the first", async ({ page }) => {
  const first = await connected(page)
  await page.goto("/admin/models")
  other.will(tried)
  await chat(page).add("wren-2")
  first.will({ status: 402, message: "No credits left" })
  other.will({ status: 401, message: "Not you" })
  await write(page, "Are you there?")
  await expect(page.getByText("The quota at OpenRouter is used up.")).toBeVisible()
  await expect(page.getByText("No credits left")).toBeVisible()
  await expect(page.getByText("Not you")).toHaveCount(0)
  await expect(quiet(page)).toHaveCount(1)
  await expect(page.getByRole("main").getByRole("link", { name: "Providers" })).toBeVisible()

  other.will({ calls: [["say", { text: "Now I am." }]] })
  first.will({ status: 402, message: "No credits left" })
  await page.getByRole("button", { name: "Try again" }).click()
  await expect(conversation(page).getByText("Now I am.")).toBeVisible()
  await expect(
    page.getByText("swift-1 can’t be used (Quota used up). wren-2 answers instead."),
  ).toBeVisible()
  first.close()
})

test("on a phone too, and a compatible provider takes its models along when it goes", async ({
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
  const { rows, press } = chat(page)
  await press("Move wren-2 up").tap()
  await expect(rows).toHaveText([/wren-2/, /swift-1/])
  const box = (await press("Remove wren-2").boundingBox())!
  expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(412)

  // A finger that drags does not scroll the page.
  const grip = (await rows.first().locator("[data-grip]").boundingBox())!
  const next = (await rows.last().boundingBox())!
  const touch = await phone.newCDPSession(page)
  const x = grip.x + grip.width / 2
  const at = (y: number) => ({ touchPoints: [{ x, y }] })
  await touch.send("Input.dispatchTouchEvent", { type: "touchStart", ...at(grip.y + 20) })
  for (const part of [0.3, 0.6, 1])
    // oxlint-disable-next-line no-await-in-loop -- a finger is in one place at a time
    await touch.send("Input.dispatchTouchEvent", {
      type: "touchMove",
      ...at(grip.y + 20 + part * (next.y + next.height - grip.y - 24)),
    })
  await touch.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] })
  await expect(rows).toHaveText([/swift-1/, /wren-2/])

  await page.goto("/admin/providers")
  const row = page.getByRole("group", { name: "The nest" })
  await row.getByRole("button", { name: "Disconnect" }).tap()
  await expect(
    row.getByText("Its models are taken out of these lists: Conversations."),
  ).toBeVisible()
  await row.getByRole("button", { name: "Disconnect The nest" }).tap()
  await expect(row).toHaveCount(0)
  await page.goto("/admin/models")
  await expect(rows).toHaveText([/swift-1/])
  await phone.close()
})
