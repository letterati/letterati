import { expect, type Page, test } from "@playwright/test"

import { administer } from "./admin"
import { visit } from "./front"
import { connected } from "./openrouter"
import { telegram } from "./telegram"

// Ferney and Voltaire are there. The bot's token is made up.
const token = "123456:made-up-for-this-test"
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
  await expect(part(page).getByText("Ferney’s bot (@ferney_test_bot)")).toBeVisible()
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
  await expect(own).toHaveText(["TelegramFerney’s bot (@ferney_test_bot)"])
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
  provider.will({ calls: [["say", { text: "Then take an umbrella." }]] })
  there.write("It rains where I am.")
  await expect(said(page, "It rains where I am.")).toContainText("Telegram")
  await expect(said(page, "Then take an umbrella.")).toContainText("Telegram")
  await expect.poll(() => there.sent).toContain("Then take an umbrella.")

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
