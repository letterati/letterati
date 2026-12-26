import { expect, type Page, test } from "@playwright/test"

import { administer, giveModel } from "./admin"
import { connected } from "./openrouter"

// Ferney and Voltaire are there and have been through a few things, some of them
// in a room.

const wakes = (page: Page) => page.getByRole("main").getByRole("region")

async function open(page: Page) {
  await administer(page, "Ferney")
  await page.getByRole("link", { name: "Timeline" }).click()
  await expect(page.getByRole("heading", { name: "Ferney Timeline" })).toBeVisible()
  await expect(wakes(page).first()).toBeVisible()
}

async function write(page: Page, text: string) {
  await page.goto("/")
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await page.getByRole("textbox").fill(text)
  await page.getByRole("textbox").press("Enter")
}

test("an answer is traced back to what the agent did for it", async ({ page }) => {
  const provider = await connected(page)
  await giveModel(page, "Ferney", "swift-1")
  provider.will(
    {
      calls: [
        ["edit_memory", { name: "Owls", old_text: "They sing", new_text: "They hoot" }],
        ["edit_memory", { name: "Owls", old_text: "", new_text: `${"tu-whit ".repeat(400)}end` }],
      ],
    },
    { calls: [["say", { text: "They hoot at night." }]] },
  )
  await write(page, "What do owls do?")
  await expect(page.getByRole("log").getByText("They hoot at night.")).toBeVisible()

  await open(page)
  const wake = wakes(page).first()
  await expect(wake.getByRole("heading", { name: "Your message" })).toBeVisible()
  await expect(wake.getByText("3 steps")).toBeVisible()
  await expect(wake.getByText("What do owls do?")).toBeVisible()
  await expect(wake.getByRole("paragraph").getByText("They hoot at night.")).toBeVisible()
  // The way it was said is not told as well, and what was not counted is no 0.
  await expect(wake.getByRole("button", { name: "say" })).toHaveCount(0)
  await expect(wake.getByText("OpenRouter · birds/swift-1")).toHaveCount(3)
  await expect(wake.getByText("10 in", { exact: true })).toHaveCount(3)
  await expect(wake.getByText("— cached")).toHaveCount(3)

  const calls = wake.getByRole("button", { name: "edit_memory" })
  await expect(calls).toHaveCount(2)
  await expect(calls.first()).toHaveText(/Failed$/)
  await expect(calls.last()).not.toHaveText(/Failed/)
  await calls.last().click()
  const texts = wake.locator("pre")
  await expect(texts.filter({ hasText: "tu-whit" })).not.toHaveText(/end$/)
  await wake.getByRole("button", { name: "Read all 3,203 characters" }).click()
  await expect(texts.filter({ hasText: "tu-whit" })).toHaveText(/end$/)
  await wake.getByRole("link", { name: "Your chat with Ferney" }).click()
  await expect(page.getByRole("log")).toBeVisible()
  provider.close()
})
