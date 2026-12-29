import { expect, type Page, test } from "@playwright/test"

import { connected } from "./openrouter"

// Ferney and Voltaire are there. Ferney writes something down, and Voltaire
// never has.

const edit = (name: string | null, from: string, to: string): [string, object] => [
  "edit_memory",
  { name, old_text: from, new_text: to },
]
const part = (page: Page, name: string) => page.getByRole("region", { name })

test("what an agent keeps is shown to the owner, and only the public part in the front", async ({
  page,
}) => {
  const asked: string[] = []
  page.on("request", (r) => asked.push(r.url()))
  const provider = await connected(page)
  provider.will(
    { calls: [edit(null, "", "- Can’t have peanuts\n- Lives in Oslo"), edit("A diet", "", "Tea")] },
    { calls: [edit(null, "Oslo", "Kyoto"), edit("A trip", "", "24 December\n**early**")] },
    { calls: [edit("A diet", "Tea", ""), ["say", { text: "I see." }]] },
  )
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await page.getByRole("textbox").fill("I moved.")
  await page.getByRole("textbox").press("Enter")
  await expect(page.getByRole("log").getByText("I see.")).toBeVisible()
  await expect(page.getByText("peanuts")).toHaveCount(0)
  await page.getByRole("link", { name: "Ferney’s page" }).click()
  await expect(page.getByRole("button", { name: "Pause", exact: true })).toBeVisible()
  await expect(page.getByRole("link", { name: "Memory" })).toHaveCount(0)
  // What it goes by everywhere is the one thing that the user writes too.
  const shared = part(page, "Public memory")
  await shared.getByRole("textbox").fill("Sign nobody up unasked.")
  await shared.getByRole("button", { name: "Save" }).click()
  await expect(shared.getByRole("button", { name: "Save" })).toBeDisabled()
  await page.getByRole("link", { name: "Settings" }).click()
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible()
  await expect(page.getByText("Memory")).toHaveCount(0)
  const others = () => asked.filter((url) => /MemoryService\/(?!GetPublic|SetPublic)/.test(url))
  expect(others()).toEqual([])

  await page.getByRole("link", { name: "Administration" }).click()
  await page.getByRole("link", { name: "Ferney" }).click()
  // Its page leads there, and does not say how much there is.
  await expect(page.getByRole("link", { name: "Memory" })).toHaveText("Memory")
  expect(others()).toEqual([])
  await page.getByRole("link", { name: "Memory" }).click()
  await expect(page.getByRole("heading", { name: "Ferney Memory" })).toBeVisible()
  const list = part(page, "Private memory")
  await expect(list.getByRole("listitem")).toHaveText(["Can’t have peanuts", "Lives in Kyoto"])
  await list.getByRole("button", { name: "All versions" }).click()
  await list.getByRole("button", { name: "Version 1" }).click()
  await expect(list.getByText("Lives in Oslo")).toBeVisible()

  await expect(part(page, "Public memory")).toContainText("Sign nobody up unasked.")
  const notes = part(page, "Notes").first()
  await notes.getByRole("button", { name: "A trip" }).click()
  await expect(notes.getByRole("strong")).toHaveText("early")
  const gone = part(page, "Deleted notes")
  await gone.getByRole("button", { name: "A diet" }).click()
  await gone.getByRole("button", { name: "Version 2" }).click()
  await expect(gone.getByText("No text.")).toBeVisible()
  await gone.getByRole("button", { name: "Version 1" }).click()
  await expect(gone.getByText("Tea")).toBeVisible()
  await expect(page.getByRole("main").getByRole("textbox")).toHaveCount(0)
  provider.close()
})
