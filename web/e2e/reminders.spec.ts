import { expect, type Page, test } from "@playwright/test"

import { connected } from "./openrouter"

// Ferney and Voltaire are there, and each has the reminder every agent has.

const none = { time: null, text: null, repeat: null, until: null, time_zone: null, reminder: null }
const reminder = (args: object): [string, object] => ["reminder", { ...none, ...args }]
const part = (page: Page, name: string) => page.getByRole("region", { name })
const preset = /Every agent has this one from the start/

test("what an agent is reminded of is shown to the owner", async ({ page }) => {
  const provider = await connected(page)
  provider.will(
    {
      calls: [
        reminder({
          action: "set",
          time: "2030-01-07 09:00",
          text: "Ask about the exam.\nIt was on Friday.",
          repeat: "weekly",
          until: "2030-03-31",
          time_zone: "Asia/Tokyo",
        }),
      ],
    },
    { calls: [reminder({ action: "set", time: "+3d", text: "Water the plants." })] },
    {
      calls: [
        reminder({ action: "cancel", reminder: "reminder_3" }),
        ["say", { text: "I will ask." }],
      ],
    },
  )
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await page.getByRole("textbox").fill("The exam is on Friday.")
  await page.getByRole("textbox").press("Enter")
  const log = page.getByRole("log")
  await expect(log.getByText("I will ask.")).toBeVisible()
  await expect(log.getByText("Ask about the exam.")).toHaveCount(0)

  await page.getByRole("link", { name: "Settings" }).click()
  await page.getByRole("link", { name: "Administration" }).click()
  await page.getByRole("link", { name: "Ferney" }).click()
  await expect(page.getByRole("link", { name: "Reminders" })).toContainText("2 to come")
  await page.getByRole("link", { name: "Reminders" }).click()
  await expect(page.getByRole("heading", { name: "Ferney Reminders" })).toBeVisible()
  const pending = part(page, "Still to come")
  await expect(pending.getByText(preset)).toBeVisible()
  await expect(pending.getByText("Ask about the exam.\nIt was on Friday.")).toBeVisible()
  await expect(pending.getByText("Every week, until March 31, 2030")).toBeVisible()
  await expect(pending.getByText("January 7 at 9:00 AM in Asia/Tokyo")).toBeVisible()
  await expect(pending.getByText("Water the plants.")).toHaveCount(0)
  const over = part(page, "Over")
  await expect(over.getByText("Water the plants.")).toBeVisible()
  await expect(over.getByText("Cancelled")).toBeVisible()
  await expect(page.getByRole("main").getByRole("button")).toHaveCount(0)
  await expect(page.getByRole("main").getByRole("textbox")).toHaveCount(0)

  await pending.getByRole("link", { name: "Your chat with Ferney" }).click()
  await expect(log.getByText("I will ask.")).toBeVisible()
  provider.close()
})
