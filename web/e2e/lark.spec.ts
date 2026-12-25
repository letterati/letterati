import { expect, type Page, test } from "@playwright/test"

import { administer } from "./admin"
import { visit } from "./front"
import { lark } from "./lark"
import { connected } from "./openrouter"
import { telegram } from "./telegram"

// Ferney is there, and on no platform. The bot's token is made up.
const token = "123456:made-up-for-this-test"
const part = (page: Page, name: string) => page.getByRole("region", { name })
const said = (page: Page, text: string) =>
  page.getByRole("log").getByRole("article").filter({ hasText: text })

async function messaging(page: Page) {
  await administer(page, "Ferney")
  await page.getByRole("link", { name: "Messaging" }).click()
  await expect(part(page, "Telegram")).toBeVisible()
}

async function talk(page: Page) {
  await page.goto("/")
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await expect(page.getByRole("textbox")).toBeVisible()
}

test("a bot on Lark by one scan, and Telegram beside it", async ({ page }) => {
  // Lark is asked every five seconds.
  test.setTimeout(90_000)
  const slowly = { timeout: 15_000 }
  const provider = await connected(page)
  const phone = await lark()
  // It is found by either name: which of the two it is shows after the scan.
  const there = part(page, "Lark")
  const button = (name: string) => there.getByRole("button", { name })
  const code = there.getByRole("img", { name: "Code to scan with Lark or Feishu" })

  await messaging(page)
  await button("Show the code").click()
  await expect(code).toBeVisible()
  await expect(there.getByText(/^Works for another \d+ min \d+ s$/)).toBeVisible()
  const link = there.getByRole("link", { name: "Open in Lark / 飞书" })
  expect(new URL((await link.getAttribute("href"))!).searchParams.get("name")).toBe("Ferney")
  await phone.say("access_denied")
  await expect(there.getByText(/^It was declined there/)).toBeVisible(slowly)

  // Leaving the page does not end it.
  await button("Show a new code").click()
  await expect(code).toBeVisible()
  await page.goto("/")
  await phone.agree()
  await messaging(page)
  await expect(there.getByText("Connected", { exact: true })).toBeVisible(slowly)
  await expect(there.getByRole("heading", { name: "Lark", exact: true })).toBeVisible()
  await expect(there.getByText(/^You, paired /)).toBeVisible()
  await expect(there).not.toContainText("?")
  await expect.poll(async () => (await phone.sent()).join()).toContain("Paired with Ferney")

  await talk(page)
  provider.will({ calls: [["say", { text: "Then come in." }]] })
  await phone.write("I am at the door.")
  await expect(said(page, "I am at the door.")).toContainText("Lark")
  await expect(said(page, "Then come in.")).toContainText("Lark")
  await expect.poll(phone.sent).toContain("Then come in.")

  // With a second platform there is something to choose, on the agent's page.
  const where = part(page, "Where it writes on its own")
  const bot = await telegram(token, { id: 123456, name: "Ferney’s bot", user: "ferney_test_bot" })
  await messaging(page)
  await part(page, "Telegram").getByLabel("Token").fill(token)
  await part(page, "Telegram").getByRole("button", { name: "Connect" }).click()
  await part(page, "Telegram").getByRole("button", { name: "Make a link" }).click()
  const open = part(page, "Telegram").getByRole("link", { name: "Open in Telegram" })
  bot.write(`/start ${new URL((await open.getAttribute("href"))!).searchParams.get("start")}`)
  await expect(part(page, "Telegram").getByText("Kim (@kim_7)")).toBeVisible()
  await expect(where).toHaveCount(0)
  await visit(page, "Ferney")
  await expect(part(page, "Messaging").getByRole("link")).toHaveText([/^Lark/, /^Telegram/])
  await expect(where.getByRole("button", { name: "Where you wrote last" })).toHaveAttribute(
    "aria-pressed",
    "true",
  )
  const fixed = where.getByRole("button", { name: "Lark", exact: true })
  await fixed.click()
  await expect(fixed).toHaveAttribute("aria-pressed", "true")
  await page.reload()
  await expect(fixed).toHaveAttribute("aria-pressed", "true")

  // It is taken away, and the agent's page says what that means until there is
  // a new choice.
  await messaging(page)
  await button("Disconnect").click()
  await expect(there.getByRole("link", { name: "Lark console" })).toBeVisible()
  await expect(there.getByRole("link", { name: "Feishu console" })).toHaveCount(0)
  await button("Disconnect Lark").click()
  await expect(button("Show the code")).toBeVisible()
  await visit(page, "Ferney")
  await expect(where.getByText(/^You had chosen Lark \/ 飞书/)).toBeVisible()
  await where.getByRole("button", { name: "Where you wrote last" }).click()
  await expect(where).toHaveCount(0)
  await messaging(page)
  await part(page, "Telegram").getByRole("button", { name: "Disconnect" }).click()
  await part(page, "Telegram").getByRole("button", { name: "Disconnect Telegram" }).click()
  await expect(part(page, "Telegram").getByText("Make a bot")).toBeVisible()
  bot.close()
  phone.close()
  provider.close()
})
