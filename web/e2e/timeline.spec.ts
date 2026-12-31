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

  // From a step to what the model was sent in it, and back.
  await wake
    .getByRole("link", { name: /^context #\d+, entry \d+$/ })
    .last()
    .click()
  await expect(page.getByRole("heading", { name: /^Ferney Context #\d+$/ })).toBeVisible()
  const request = page.getByRole("region", { name: /^Request of step \d+$/ })
  await expect(request.getByText("identical to what was sent")).toBeVisible()
  await request.getByRole("button", { name: /Received events .*What do owls do\?/ }).click()
  const text = page.getByRole("region", { name: "Text" })
  await expect(text.getByText("What do owls do?")).toBeVisible()
  // The text lies over the request here, where there is no room for a third column.
  await text.getByRole("button", { name: "Back to the request" }).click()
  await expect(text).toHaveCount(0)
  // Of the parts that a request is made of, one is enough for the list.
  const parts = request.getByRole("list", { name: "Composition of the request (estimate)" })
  await parts.getByRole("button", { name: "Tool definitions" }).click()
  await expect(request.getByRole("button", { name: /Received events .*owls/ })).toHaveCount(0)
  await request
    .getByRole("button", { name: /^Tool definitions/ })
    .last()
    .click()
  await text.getByRole("button", { name: /^edit_memory/ }).click()
  await expect(text.locator("pre", { hasText: "properties" })).toBeVisible()
  await text.press("Escape")
  await request.getByRole("link", { name: "Show in the timeline", exact: true }).click()
  await expect(page.getByRole("button", { name: "From this step" })).toBeVisible()
  await expect(wake.getByText("10 in", { exact: true })).toHaveCount(1)

  await wake.getByRole("link", { name: "Your chat with Ferney" }).click()
  await expect(page.getByRole("log")).toBeVisible()
  provider.close()
})
