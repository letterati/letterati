import { expect, type Page, test } from "@playwright/test"

import { administer } from "./admin"
import { visit } from "./front"
import { connected } from "./openrouter"
import { telegram } from "./telegram"

// Ferney and Voltaire are there. The bot's token is made up, and so are Mira and Omar.
const token = "123456:made-up-for-this-test"
const mira = { id: 21, name: "Mira", user: "mira_21" }
const omar = { id: 22, name: "Omar", user: "omar_22" }
const part = (page: Page) => page.getByRole("region", { name: "Telegram" })
const button = (page: Page, name: string) => part(page).getByRole("button", { name })
const said = (page: Page, text: string) =>
  page.getByRole("log").getByRole("article").filter({ hasText: text })

async function messaging(page: Page, agent: string) {
  await administer(page, agent)
  await page.getByRole("link", { name: "Messaging" }).click()
  await expect(part(page)).toBeVisible()
}

async function connect(page: Page, typed: string) {
  await part(page).getByLabel("Token").fill(typed)
  await button(page, "Connect").click()
}

test("one conversation, here and in Telegram", async ({ page }) => {
  const provider = await connected(page)
  const there = await telegram(token, { id: 123456, name: "Ferney’s bot", user: "ferney_test_bot" })

  await messaging(page, "Ferney")
  await connect(page, "123456:of-nobody-at-all")
  await expect(part(page).getByText(/^Telegram doesn’t know this token/)).toBeVisible()
  await connect(page, token)
  // It is called as the agent is from then on.
  await expect(part(page).getByText("Ferney (@ferney_test_bot)")).toBeVisible()
  await expect(part(page).getByText("Connected", { exact: true })).toBeVisible()
  await expect(page.locator("body")).not.toContainText(token)

  await button(page, "Make a link").click()
  const open = part(page).getByRole("link", { name: "Open in Telegram" })
  const link = new URL((await open.getAttribute("href"))!)
  expect(link.origin + link.pathname).toBe("https://t.me/ferney_test_bot")
  await expect(part(page).getByText(/^Works once, for another \d+ min \d+ s$/)).toBeVisible()
  // The page hears of it by itself.
  there.write(`/start ${link.searchParams.get("start")}`)
  await expect(part(page).getByText("Kim (@kim_7)")).toBeVisible()
  await expect(open).toHaveCount(0)
  await expect.poll(() => there.sent.join()).toContain("Paired with Ferney")

  await page.getByRole("link", { name: "Back", exact: true }).click()
  await expect(page.getByRole("link", { name: "Messaging" })).toContainText("Telegram")

  // The page of the agent says so, and leads there. With one platform there is
  // nothing to choose.
  await visit(page, "Ferney")
  const own = page.getByRole("region", { name: "Messaging" }).getByRole("link")
  await expect(own).toHaveText(["TelegramFerney (@ferney_test_bot)"])
  await expect(page.getByRole("region", { name: "Where it writes on its own" })).toHaveCount(0)
  await own.click()
  await expect(part(page).getByText("Kim (@kim_7)")).toBeVisible()

  // Another agent cannot have the same bot.
  await messaging(page, "Voltaire")
  await connect(page, token)
  await expect(part(page).getByText(/^Ferney has this bot already/)).toBeVisible()

  await page.getByRole("link", { name: "Back to chat" }).click()
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await expect(page.getByRole("textbox")).toBeVisible()
  provider.will({ calls: [["say", { text: ["Then take an umbrella.", "And a hat."] }]] })
  there.write("It rains where I am.")
  await expect(said(page, "It rains where I am.")).toContainText("Telegram")
  // Of several in a row only the last says when and where.
  await expect(said(page, "Then take an umbrella.")).toBeVisible()
  await expect(said(page, "And a hat.")).toContainText("Telegram")
  await expect.poll(() => there.sent.slice(-2)).toEqual(["Then take an umbrella.", "And a hat."])

  provider.will({ calls: [["say", { text: "Then she needs one too." }]] })
  there.write("It rains here as well.", undefined, undefined, undefined, "Lee")
  await expect(said(page, "It rains here as well.")).toContainText("Forwarded from Lee")
  await expect(said(page, "Then she needs one too.")).toBeVisible()

  // What is said here is answered here.
  provider.will({ calls: [["say", { text: "Only here." }]] })
  await page.getByRole("textbox").fill("And now from the page.")
  await page.getByRole("textbox").press("Enter")
  await expect(said(page, "Only here.")).toBeVisible()
  await expect(said(page, "Only here.")).not.toContainText("Telegram")

  there.refuse({ code: 403, description: "Forbidden: bot was blocked by the user" })
  provider.will({ calls: [["say", { text: "Are you still there?" }]] })
  there.write("Back in a moment.")
  await expect(
    page.getByRole("log").getByText(/^Not delivered on Telegram: the bot may/),
  ).toBeVisible()
  expect(there.sent).not.toContain("Only here.")
  expect(there.sent).not.toContain("Are you still there?")

  await messaging(page, "Ferney")
  await button(page, "Unpair").click()
  await expect(part(page).getByText("Pair your account")).toBeVisible()
  await button(page, "Disconnect").click()
  await button(page, "Disconnect Telegram").click()
  await expect(part(page).getByText("Make a bot")).toBeVisible()
  await page.goto("/")
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await expect(said(page, "It rains where I am.")).toContainText("Telegram")
  there.close()
  provider.close()
})

const contacts = (page: Page) => page.getByRole("region", { name: "Contacts" })
const row = (page: Page, name: string) => contacts(page).getByRole("link", { name })
const box = (page: Page) => page.getByPlaceholder("Only Ferney sees this")
const wide = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)

test("others write to an agent, and the user decides who may", async ({ page }) => {
  const provider = await connected(page)
  // A bot of its own: Letterati knows the messages of the one above by their numbers.
  const other = "234567:made-up-for-this-test"
  const there = await telegram(other, {
    id: 234567,
    name: "Ferney’s bot",
    user: "ferney_other_bot",
  })
  await visit(page, "Ferney")
  await expect(page.getByRole("region", { name: "Messaging" })).toBeVisible()
  await expect(contacts(page)).toHaveCount(0)

  const agentId = page.url().split("/").at(-2)!
  const headers = { origin: new URL(page.url()).origin }
  const call = async (method: string, data: object) => {
    const res = await page.request.post(`/rpc/letterati.v1.IMService/${method}`, { data, headers })
    expect(res.status(), await res.text()).toBe(200)
    return (await res.json()) as { url?: string }
  }
  await call("ConnectTelegram", { agentId, token: other })
  const { url } = await call("CreateIMLink", { agentId, platform: "telegram" })
  there.write(`/start ${new URL(url!).searchParams.get("start")}`)
  await expect.poll(() => there.sent.join()).toContain("Paired with Ferney")
  const paired = there.sent.length

  // Whoever is not let in gets no answer, and the side says nothing of it.
  there.write("May I come in?", undefined, undefined, mira)
  await expect(contacts(page).getByRole("link")).toContainText("1 refused")
  await expect(page.getByRole("navigation", { name: "Main" })).not.toContainText("unread")
  await contacts(page).getByRole("link").click()
  await expect(row(page, "Mira")).toHaveCount(0)
  await contacts(page).getByRole("button", { name: "1 refused" }).click()
  await expect(row(page, "Mira")).toContainText("Telegram · Refused by default")
  await row(page, "Mira").click()
  await expect(said(page, "May I come in?")).toBeVisible()
  await expect(box(page)).toHaveCount(0)
  await expect(page.getByText(/^Mira cannot talk with Ferney in private/)).toBeVisible()
  const side = page.getByRole("navigation", { name: "Main" })
  await expect(side.getByRole("link", { name: "Ferney" })).toHaveAttribute("aria-current", "page")

  // Letting her in is asked once more, by her account.
  await page.getByRole("button", { name: "Allow", exact: true }).click()
  const dialog = page.getByRole("dialog")
  await expect(dialog.getByText(/^Allow Mira \(@mira_21\) · Telegram to talk/)).toBeVisible()
  await dialog.getByRole("button", { name: "Allow", exact: true }).last().click()
  await expect(dialog.getByText("Mira can talk with Ferney in private.")).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(box(page)).toBeVisible()
  expect(there.sent).toHaveLength(paired)

  provider.will({ calls: [["say", { text: "Come in." }]] })
  there.write("And *now*?", undefined, undefined, mira)
  await expect(said(page, "Come in.")).toContainText("Telegram")
  // What she typed is no Markdown.
  await expect(said(page, "And *now*?")).toBeVisible()
  await expect.poll(() => there.sent).toContain("Come in.")

  // What the user says there is for the agent alone, and it may answer so.
  provider.will({ calls: [["say", { text: "I will be.", whisper: true }]] })
  await box(page).fill("Be brief with her.")
  await box(page).press("Enter")
  await expect(said(page, "Be brief with her.")).toContainText("whispered")
  await expect(said(page, "I will be.")).toContainText("whispered")
  expect(there.sent.join()).not.toMatch(/brief|I will be/)

  // Blocked, she is not answered, and there is nowhere to whisper.
  await page.getByRole("button", { name: "About Mira" }).click()
  await dialog.getByRole("button", { name: "Block", exact: true }).click()
  await expect(dialog.getByText(/^Mira is blocked/)).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(box(page)).toHaveCount(0)
  await expect(page.getByText("You blocked Mira")).toBeVisible()
  there.write("Hello?", undefined, undefined, mira)
  await expect(said(page, "Hello?")).toBeVisible()

  // It leads back to the list as it was left.
  await page.getByRole("link", { name: "Back", exact: true }).click()
  await expect(row(page, "Mira")).toContainText("Blocked")

  // Letting everybody in is asked too.
  const rules = page.getByRole("region", { name: "Private chats" })
  await rules.getByRole("button", { name: "Allow", exact: true }).click()
  await expect(rules.getByText(/^Anybody who finds Ferney/)).toBeVisible()
  await rules.getByRole("button", { name: "Allow everybody" }).click()
  await expect(rules.getByText(/^Everybody can talk with Ferney/)).toBeVisible()
  const remembers = { old_text: "", new_text: "Omar sails on *Sundays*." }
  provider.will(
    { calls: [["edit_memory", remembers]] },
    { calls: [["say", { text: "Hello, Omar." }]] },
  )
  there.write("Hello from Omar.", undefined, undefined, omar)
  await expect(row(page, "Omar")).toContainText("Telegram")
  await expect(row(page, "Omar")).not.toContainText("llowed")
  await expect(row(page, "Omar")).toContainText("2 unread")
  await row(page, "Omar").click()
  await expect(said(page, "Hello, Omar.")).toBeVisible()
  await page.getByRole("link", { name: "Back", exact: true }).click()
  await expect(row(page, "Omar")).not.toContainText("unread")

  const limit = rules.getByLabel("Wakes per person within 24 hours")
  await expect(limit).toHaveValue("48")
  await limit.fill("0")
  await limit.press("Enter")
  await expect(rules.getByText("Enter a whole number from 1 to 500.")).toBeVisible()
  await limit.fill("1")
  await limit.press("Enter")
  await expect(rules.getByText("Enter a whole number")).toHaveCount(0)
  await page.reload()
  await expect(limit).toHaveValue("1")

  // He used it up, so the next waits, and the page says so.
  there.write("Are you still there?", undefined, undefined, omar)
  await page.setViewportSize({ width: 390, height: 780 })
  expect(await wide(page)).toBe(true)
  await row(page, "Omar").click()
  await expect(page.getByText(/^Limit reached until/)).toBeVisible()
  await expect(box(page)).toBeVisible()
  expect(await wide(page)).toBe(true)
  await page.getByRole("link", { name: "Back", exact: true }).click()
  await rules.getByRole("button", { name: "Refuse", exact: true }).click()
  await expect(contacts(page).getByRole("button", { name: "2 refused" })).toBeVisible()
  await page.setViewportSize({ width: 1280, height: 720 })

  // What it keeps about him is for the administration to look at.
  await administer(page, "Ferney")
  await page.getByRole("link", { name: "Memory" }).click()
  const people = page.getByRole("region", { name: "About other people" })
  await people.getByRole("button", { name: "Omar" }).click()
  await expect(people.getByText("Omar sails on Sundays.")).toBeVisible()
  await page.getByRole("link", { name: "Back", exact: true }).click()
  await page.getByRole("link", { name: "Timeline" }).click()
  await expect(page.getByRole("link", { name: "Private chat with Omar" }).first()).toBeVisible()

  await call("DisconnectIM", { agentId, platform: "telegram" })
  await visit(page, "Ferney")
  await expect(page.getByRole("region", { name: "Messaging" })).toBeVisible()
  await expect(contacts(page)).toHaveCount(0)
  there.close()
  provider.close()
})

test("private chats can have a model of their own", async ({ page }) => {
  const provider = await connected(page)
  const choice = page.getByRole("combobox", { name: "Private chats with others" })
  await page.goto("/admin/models")
  await expect(choice).toHaveValue("Same as otherwise")
  await choice.click()
  await page.getByRole("option", { name: "swift-2" }).click()
  await expect(choice).toHaveValue("swift-2")
  await administer(page, "Ferney")
  await expect(choice).toHaveValue("Default (swift-2)")
  await choice.click()
  await page.getByRole("option", { name: "swift-1", exact: true }).click()
  await expect(choice).toHaveValue("swift-1")
  await expect(page.getByRole("combobox", { name: "Model", exact: true })).toHaveValue(
    "Default (swift-1)",
  )
  // The others go on with one model for everything.
  await choice.click()
  await page.getByRole("option", { name: "Default (swift-2)" }).click()
  await page.goto("/admin/models")
  await choice.click()
  await page.getByRole("option", { name: "Same as otherwise" }).click()
  await expect(choice).toHaveValue("Same as otherwise")
  provider.close()
})
