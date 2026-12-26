import { devices, expect, type Page, test } from "@playwright/test"

import { administer, giveModel, modelsFor } from "./admin"
import { computer } from "./computer"
import { connected } from "./openrouter"
import { session } from "./session"

// Ferney is there and has been talked with. Voltaire is the second, with a
// model of his own.
test.describe.configure({ mode: "serial" })

const side = (page: Page) => page.getByRole("navigation", { name: "Main" })
const row = (page: Page, name: string) => side(page).getByRole("link", { name })
const box = (page: Page) => page.getByRole("textbox")
const log = (page: Page) => page.getByRole("log")
/** What the side of the administration leads to. */
const admin = (page: Page, name: string) =>
  page.getByRole("navigation", { name: "Administration" }).getByRole("link", { name })
const model = (page: Page, of: string) => page.getByRole("combobox", { name: of, exact: true })

test("a second letter is written, comes back, is taken back, and wakes one agent", async ({
  page,
}) => {
  const provider = await connected(page)
  const ferney = page.url()
  await box(page).fill("I was about to say")

  await row(page, "New agent").click()
  const letter = page.getByRole("textbox", { name: "Letter" })
  await letter.fill("Is it you?")
  await page.getByLabel("Its name").fill("Voltaire")
  await expect(model(page, "Model")).toHaveValue("Default (swift-1)")
  await model(page, "Model").fill("2")
  await page.getByRole("option", { name: "swift-2" }).click()

  const machine = page.getByRole("switch", { name: "Give it a machine of its own" })
  await expect(machine).toBeChecked()
  await page.getByText("Give it a machine of its own").click()

  // Going elsewhere loses nothing, on either page.
  await row(page, "Ferney").click()
  await expect(page).toHaveURL(ferney)
  await expect(box(page)).toHaveValue("I was about to say")
  await page.goBack()
  await expect(letter).toHaveValue("Is it you?")
  const written = page.url()
  await page.reload()
  await expect(page).toHaveURL(written)
  await expect(letter).toHaveValue("Is it you?")
  await expect(model(page, "Model")).toHaveValue("swift-2")
  await expect(machine).not.toBeChecked()
  await expect(page.getByRole("button", { name: "Take the letter back" })).toBeHidden()

  provider.willAs("birds/swift-2", { status: 402, message: "Insufficient credits" })
  await page.getByRole("button", { name: "Send" }).click()
  await expect(page.getByText("The letter did not arrive")).toBeVisible()
  await expect(page.getByText("The quota at OpenRouter is used up.")).toBeVisible()
  await expect(row(page, "Voltaire").getByText("Stuck")).toBeVisible()
  await expect(page).toHaveURL(written)

  await page.getByRole("button", { name: "Take the letter back" }).click()
  await expect(row(page, "Voltaire")).toBeHidden()
  await expect(page).toHaveURL(ferney)
  await row(page, "New agent").click()
  await expect(page).not.toHaveURL(written)
  await expect(page.getByLabel("Its name")).toHaveValue("Voltaire")
  await expect(letter).toHaveValue("Is it you?")
  await expect(model(page, "Model")).toHaveValue("swift-2")

  // Pressed twice, with the first answer lost, it is still one letter.
  const read = Promise.withResolvers<void>()
  provider.willAs("birds/swift-2", {
    calls: [["say", { text: "It is I." }]],
    after: read.promise,
  })
  await page.route(/AgentService\/WriteFirstLetter$/, async (route) => {
    await route.fetch()
    await route.abort()
  })
  await page.getByRole("button", { name: "Send" }).dblclick()
  await expect(page.getByText("Reading your letter")).toBeVisible()
  await expect(row(page, "Voltaire").getByText("Working")).toBeAttached()
  read.resolve()
  await expect(page.getByText("It is I.")).toBeVisible()
  await expect(row(page, "Voltaire")).toHaveCount(1)
  await expect(row(page, "Voltaire").getByText("unread")).toHaveCount(0)
  // The next letter begins anew.
  await row(page, "New agent").click()
  await expect(page.getByLabel("Its name")).toHaveValue("")

  await page.goto("/agents/00000000-0000-4000-8000-000000000000")
  await expect(page.getByText("Nothing at this address")).toBeVisible()
  await page.getByRole("link", { name: "Go home" }).click()
  await expect(page.getByText("It is I.")).toBeVisible()
  provider.close()
})

test("both work at once, and what one says is unread until a page shows it", async ({
  page,
  context,
}) => {
  const provider = await connected(page)
  const other = await context.newPage()
  await row(page, "Ferney").click()
  await other.goto("/")
  await row(other, "Voltaire").click()

  const one = Promise.withResolvers<void>()
  const two = Promise.withResolvers<void>()
  provider.willAs("birds/swift-1", { calls: [["say", { text: "I am." }]], after: one.promise })
  provider.willAs("birds/swift-2", { calls: [["say", { text: "I am not." }]], after: two.promise })
  await box(page).fill("Are you busy?")
  await box(page).press("Enter")
  await box(other).fill("And you?")
  await box(other).press("Enter")
  for (const name of ["Ferney", "Voltaire"])
    // oxlint-disable-next-line no-await-in-loop -- both are there at once
    await expect(row(page, name).getByText("Working")).toBeAttached()

  await row(page, "New agent").click()
  one.resolve()
  await expect(row(page, "Ferney").getByText("1 unread")).toBeAttached()
  await expect(row(other, "Ferney").getByText("1 unread")).toBeAttached()
  // The other has not finished, and nobody waits for it.
  await expect(row(page, "Voltaire").getByText("Working")).toBeAttached()
  two.resolve()
  await expect(log(other).getByText("I am not.")).toBeVisible()
  // It is open there, so it is read here.
  await expect(row(page, "Voltaire").getByText("Working")).toHaveCount(0)
  await expect(row(page, "Voltaire").getByText("unread")).toHaveCount(0)

  await row(other, "Ferney").click()
  await expect(log(other).getByText("I am.", { exact: true })).toBeVisible()
  await expect(row(other, "Ferney").getByText("unread")).toHaveCount(0)
  await expect(row(page, "Ferney").getByText("unread")).toHaveCount(0)
  provider.close()
})

test("one whose model is gone gets another on its own page", async ({ page }) => {
  const provider = await connected(page)
  provider.willAs("birds/swift-2", { status: 404, message: "No such model" })
  await row(page, "Voltaire").click()
  await box(page).fill("Still there?")
  await box(page).press("Enter")
  await expect(page.getByText("No such model")).toBeVisible()
  const main = page.getByRole("main")
  await expect(main.getByRole("link", { name: "Models and uses" })).toHaveCount(0)
  await main.getByRole("link", { name: "Voltaire’s model" }).click()
  const { list, rows } = modelsFor(page, "Conversations")
  await expect(rows).toHaveText([/swift-2OpenRouter/])
  provider.willAs("birds/swift-1", { calls: [["say", { text: "I am now." }]] })
  await list.getByRole("button", { name: "Default", exact: true }).click()
  await expect(list.getByText("swift-1")).toBeVisible()
  await page.getByRole("link", { name: "Back to chat" }).click()
  await row(page, "Voltaire").click()
  await expect(log(page).getByText("I am now.")).toBeVisible()
  await giveModel(page, "Voltaire", "swift-2")
  await page.getByRole("link", { name: "Back to chat" }).click()

  // The default is another matter: that is chosen for all.
  provider.willAs("birds/swift-1", { status: 404, message: "No such model" })
  await row(page, "Ferney").click()
  await box(page).fill("And you?")
  await box(page).press("Enter")
  await expect(page.getByText("No such model")).toBeVisible()
  await expect(main.getByRole("link", { name: "Ferney’s model" })).toHaveCount(0)
  await expect(main.getByRole("link", { name: "Models and uses" })).toBeVisible()
  provider.willAs("birds/swift-1", { calls: [["say", { text: "Me too." }]] })
  await page.getByRole("button", { name: "Try again" }).click()
  await expect(log(page).getByText("Me too.")).toBeVisible()
  provider.close()
})

for (const [on, width] of [
  ["a desktop", 1280],
  ["a phone", 390],
] as const)
  test(`on ${on} the administration leads to an agent, and that to all it has`, async ({
    page,
  }) => {
    const phone = width < 768
    await page.setViewportSize({ width, height: 800 })
    await page.goto("/admin")
    const list = page.getByRole("navigation", { name: "Administration" })
    const main = page.getByRole("main")
    const back = page.getByRole("link", { name: "Back", exact: true })
    await expect(list.getByRole("heading")).toHaveText(["Agents", "Shared"])
    await admin(page, "Ferney").click()
    await expect(page).toHaveURL(/\/admin\/agents\/[0-9a-f-]{36}$/)
    const own = page.url()
    for (const name of ["Messaging", "Reminders", "Memory"]) {
      // oxlint-disable no-await-in-loop -- one page after the other
      await main.getByRole("link", { name }).click()
      await expect(page.getByRole("heading", { name: `Ferney ${name}`, level: 1 })).toBeVisible()
      if (!phone) await expect(admin(page, "Ferney")).toHaveAttribute("aria-current", "page")
      await back.click()
      await expect(page).toHaveURL(own)
      // oxlint-enable no-await-in-loop
    }
    // What is between the user and the agent is not here.
    await expect(main.getByRole("link", { name: "Space" })).toHaveCount(0)
    await expect(main.getByRole("textbox")).toHaveCount(0)
    await expect(main.getByRole("button", { name: "Pause", exact: true })).toHaveCount(0)
    if (phone) {
      await back.click()
      await expect(page).toHaveURL("/admin")
    } else await expect(back).toBeHidden()
  })

for (const [on, width] of [
  ["a desktop", 1280],
  ["a phone", 390],
] as const)
  test(`on ${on} the conversation leads to the page of its agent, and that back`, async ({
    page,
  }) => {
    const phone = width < 768
    await page.setViewportSize({ width, height: 800 })
    const main = page.getByRole("main")
    const part = (name: string) => page.getByRole("region", { name, exact: true })
    const button = (name: string) => page.getByRole("button", { name })
    const back = page.getByRole("link", { name: "Back", exact: true })
    await page.goto("/")
    await row(page, "Ferney").click()
    const talk = page.url()
    const way = main.getByRole("link", { name: "Ferney’s page" })
    expect((await way.boundingBox())!.height).toBeGreaterThanOrEqual(44)
    await way.click()
    await expect(page).toHaveURL(`${talk}/profile`)
    await expect(page.getByRole("heading", { name: "Ferney", level: 1 })).toBeVisible()
    if (!phone) await expect(row(page, "Ferney")).toHaveAttribute("aria-current", "page")
    // It came with a machine, and another cannot have that.
    const machine = part("Spaces").getByRole("group", { name: "Ferney" })
    await expect(machine).toContainText("Exclusive · Main Space")
    await back.click()
    await expect(page).toHaveURL(talk)
    if (phone) await back.click()

    await row(page, "Voltaire").click()
    await main.getByRole("link", { name: "Voltaire’s page" }).click()
    const own = page.url()
    await expect(part("Spaces").getByRole("group")).toHaveCount(0)
    await expect(button("Give it a Space")).toHaveCount(0)
    await part("Spaces").getByRole("link", { name: "Add a Space" }).click()
    await expect(page).toHaveURL("/admin/spaces")
    await main.getByRole("link", { name: "Ferney" }).click()
    await expect(page).toHaveURL(/\/admin\/spaces\/[0-9a-f-]{36}$/)
    const taken = page.url().split("/").at(-1)
    await expect(main.getByRole("link", { name: "Give to" })).toHaveCount(0)
    await main.getByRole("link", { name: "Ferney" }).click()
    await expect(page).toHaveURL(`${talk}/profile`)

    // An address may ask for anything.
    for (const give of ["5", "nothing", "00000000-0000-4000-8000-000000000000", taken]) {
      // oxlint-disable no-await-in-loop -- one page after the other
      await page.goto(`${own}?give=${give}`)
      await expect(part("Spaces").getByRole("link", { name: "Add a Space" })).toBeVisible()
      await expect(button("Give to Voltaire")).toHaveCount(0)
      // oxlint-enable no-await-in-loop
    }
    await part("Messaging").getByRole("link", { name: "None yet" }).click()
    await expect(page.getByRole("heading", { name: "Voltaire Messaging" })).toBeVisible()
    await page.goto("/agents/00000000-0000-4000-8000-000000000000/profile")
    await expect(page.getByText("Nothing at this address")).toBeVisible()
  })

test("without its provider a model keeps its place, and the page says where to go", async ({
  page,
}) => {
  const provider = await connected(page)
  await administer(page, "Voltaire")
  await expect(modelsFor(page, "Conversations").rows).toHaveText([/swift-2/])
  await admin(page, "Providers").click()
  const service = page.getByRole("group", { name: "OpenRouter" })
  await expect(service.getByText("Used for: Conversations, Conversations (Voltaire)")).toBeVisible()
  await service.getByRole("button", { name: "Disconnect" }).click()
  await expect(
    service.getByText("No connected model of its own to talk with is left to: Voltaire."),
  ).toBeVisible()
  await service.getByRole("button", { name: "Disconnect OpenRouter" }).click()
  await expect(service.getByText("Connected")).toHaveCount(0)
  await admin(page, "Voltaire").click()
  const { rows } = modelsFor(page, "Conversations")
  await expect(rows).toHaveText([/swift-2OpenRouterNot connected/])
  await expect(page.getByRole("link", { name: "Connect a provider first" })).toBeVisible()
  await rows.getByRole("link", { name: "Connect" }).click()
  await expect(page.getByRole("heading", { name: "Providers", level: 1 })).toBeVisible()
  provider.close()

  const again = await connected(page)
  await administer(page, "Voltaire")
  await expect(rows).toHaveText([/swift-2OpenRouterEffort of swift-2/])
  await giveModel(page, "Voltaire")
  again.close()
})

test("agents that share a model share how much it takes", async ({ page }) => {
  const provider = await connected(page)
  const rack = await computer([{ id: "goose", context_length: 131_072 }, { id: "heron" }])
  await page.goto("/admin/providers")
  const add = page.getByRole("group", { name: "OpenAI-compatible API" })
  await add.getByRole("button", { name: "Connect" }).click()
  await add.getByLabel("Provider name").fill("The rack")
  await add.getByLabel("API address").fill(rack.url)
  await add.getByRole("button", { name: "Connect" }).click()
  const service = page.getByRole("group", { name: "The rack" })
  const length = page.getByLabel("Context length")
  const { list, rows, add: take, press } = modelsFor(page, "Conversations")
  /** Has an agent talk with this one alone. */
  const choose = async (name: string, to: string, before: string) => {
    await admin(page, name).click()
    await list.getByRole("button", { name: "Its own" }).click()
    await expect(rows).toHaveText([new RegExp(before)])
    await take(to)
    await press(`Remove ${before}`).click()
    await expect(rows).toHaveText([new RegExp(to)])
    await admin(page, "Providers").click()
  }
  await expect(service).toBeVisible()
  await expect(length).toHaveCount(0)
  await choose("Ferney", "goose", "swift-1")
  await choose("Voltaire", "heron", "swift-1")
  await expect(length).toHaveCount(2)
  await expect(service.getByRole("textbox", { name: "Context length heron" })).toHaveValue("")
  const goose = service.getByRole("textbox", { name: "Context length goose" })
  await expect(goose).toHaveAttribute("placeholder", "131,072")
  await choose("Voltaire", "goose", "heron")
  await expect(length).toHaveCount(1)
  await expect(goose).toBeVisible()

  await service.getByRole("button", { name: "Disconnect" }).click()
  await service.getByRole("button", { name: "Disconnect The rack" }).click()
  await expect(service).toHaveCount(0)
  await expect(length).toHaveCount(0)
  await admin(page, "Voltaire").click()
  await expect(list.getByRole("button", { name: "Default", exact: true })).toHaveAttribute(
    "aria-pressed",
    "true",
  )
  rack.close()
  provider.close()
})

test("on a phone the list comes first, and every page leads back to it", async ({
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
  await page.goto("/")
  await expect(row(page, "Ferney")).toBeVisible()
  await expect(page).toHaveURL("/")
  await row(page, "Voltaire").click()
  await expect(log(page).getByText("I am not.")).toBeVisible()
  await expect(side(page)).toBeHidden()
  await box(page).fill("On the way")
  await page.getByRole("link", { name: "Back" }).click()
  await row(page, "Ferney").click()
  await expect(box(page)).toHaveValue("")
  await page.goBack()
  await row(page, "Voltaire").click()
  await expect(box(page)).toHaveValue("On the way")
  await page.getByRole("link", { name: "Back" }).click()

  await row(page, "New agent").click()
  await expect(page.getByLabel("Its name")).toBeVisible()
  await page.getByRole("link", { name: "Back" }).click()
  await row(page, "Settings").click()
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible()
  await page.getByRole("link", { name: "Back" }).click()
  await expect(row(page, "Ferney")).toBeVisible()
  await phone.close()
})
