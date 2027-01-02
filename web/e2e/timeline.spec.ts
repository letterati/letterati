import { expect, type Page, test } from "@playwright/test"

import { administer, giveModel } from "./admin"
import { connected } from "./openrouter"

// Ferney and Voltaire are there and have been through a few things, some of them
// in a room.

const list = (page: Page) => page.getByRole("region", { name: "Wakes" }).getByRole("link")

async function open(page: Page) {
  await administer(page, "Ferney")
  await page.getByRole("link", { name: "Timeline" }).click()
  await expect(page.getByRole("heading", { name: "Ferney Timeline" })).toBeVisible()
  await expect(list(page).first()).toBeVisible()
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
        ["edit_memory", { memory: "note:Owls", old_text: "They sing", new_text: "They hoot" }],
        [
          "edit_memory",
          { memory: "note:Owls", old_text: "", new_text: `${"tu-whit ".repeat(400)}end` },
        ],
      ],
    },
    { calls: [["say", { text: "They hoot at night." }]] },
  )
  await write(page, "What do owls do?")
  await expect(page.getByRole("log").getByText("They hoot at night.")).toBeVisible()

  await open(page)
  const first = list(page).first()
  await expect(first).toHaveText(/Your message.*What do owls do\?.*They hoot at night\..*3 steps/)
  await expect(first).toHaveAttribute("aria-current")
  const wake = page.getByRole("region", { name: "Your message", exact: true })
  await expect(wake.getByRole("button", { name: "What do owls do?" })).toBeVisible()
  await expect(wake.getByRole("button", { name: "They hoot at night." })).toBeVisible()
  // The way it was said is not told as well.
  await expect(wake.getByText("say", { exact: true })).toHaveCount(0)

  // All there is to one step, in which one of two calls failed. What was not counted is no 0.
  await wake.getByRole("button", { name: /edit_memory.*Failed.*edit_memory/ }).click()
  const step = page.getByRole("region", { name: /^Step \d+$/ })
  await expect(step.getByText("OpenRouter · birds/swift-1")).toBeVisible()
  await expect(step.getByText(/^Input\s*10$/)).toBeVisible()
  await expect(step.getByText(/^Cache read\s*—$/)).toBeVisible()
  await expect(step.getByRole("heading", { name: /^edit_memory/ })).toHaveText([
    /Failed$/,
    "edit_memory",
  ])
  // A long text is only begun in the list, and is read to its end where it is opened.
  await expect(step.locator("pre", { hasText: "tu-whit" })).toHaveText(/end$/)

  // From a step to what the model was sent in it, and back.
  await step.getByRole("link", { name: /^context #\d+, entry \d+$/ }).click()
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
  await expect(step.getByRole("heading", { name: /^edit_memory/ })).toHaveCount(2)
  // The step lies over its wake here, where there is no room for a third column.
  await step.getByRole("button", { name: "Back to the wake" }).click()
  await expect(step).toHaveCount(0)

  await wake.getByRole("link", { name: "Your chat with Ferney" }).click()
  await expect(page.getByRole("log")).toBeVisible()
  provider.close()
})
