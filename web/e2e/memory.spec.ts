import { devices, expect, type Page, test } from "@playwright/test"

import { connected } from "./openrouter"
import { session } from "./session"

// Ferney and Voltaire are there. Ferney writes something down, and Voltaire
// never has.
test.describe.configure({ mode: "serial" })

const edit = (name: string | null, from: string, to: string): [string, object] => [
  "edit_memory",
  { name, old_text: from, new_text: to },
]
const part = (page: Page, name: string) => page.getByRole("region", { name })

test("what an agent keeps is shown to the owner, and nowhere in the front", async ({ page }) => {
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
  await page.getByRole("link", { name: "Settings" }).click()
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible()
  await expect(page.getByText("Memory")).toHaveCount(0)
  expect(asked.filter((url) => /memor/i.test(url))).toEqual([])

  await page.getByRole("link", { name: "Administration" }).click()
  await page.getByRole("link", { name: "Ferney" }).click()
  // Its page leads there, and does not say how much there is.
  await expect(page.getByRole("link", { name: "Memory" })).toHaveText("Memory")
  expect(asked.filter((url) => /MemoryService/.test(url))).toEqual([])
  await page.getByRole("link", { name: "Memory" }).click()
  await expect(page.getByRole("heading", { name: "Ferney Memory" })).toBeVisible()
  const list = part(page, "List")
  await expect(list.getByText("- Can’t have peanuts\n- Lives in Kyoto")).toBeVisible()
  await list.getByRole("button", { name: "All versions" }).click()
  await list.getByRole("button", { name: "Version 1" }).click()
  await expect(list.getByText("- Lives in Oslo")).toBeVisible()

  const documents = part(page, "Documents").first()
  await documents.getByRole("button", { name: "A trip" }).click()
  await expect(documents.getByText("**early**")).toBeVisible() // as it was written
  const gone = part(page, "Deleted documents")
  await gone.getByRole("button", { name: "A diet" }).click()
  await gone.getByRole("button", { name: "Version 2" }).click()
  await expect(gone.getByText("No text.")).toBeVisible()
  await gone.getByRole("button", { name: "Version 1" }).click()
  await expect(gone.getByText("Tea")).toBeVisible()
  await expect(page.getByRole("main").getByRole("textbox")).toHaveCount(0)
  provider.close()
})

test("on a phone too, and each agent has its own", async ({ browser, baseURL }) => {
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const page = await phone.newPage()
  await page.goto("/admin")
  await page.getByRole("link", { name: "Voltaire" }).click()
  await page.getByRole("link", { name: "Memory" }).click()
  await expect(page.getByText("The list is empty.")).toBeVisible()
  await expect(page.getByText("There are no documents.")).toBeVisible()
  await page.getByRole("link", { name: "Back" }).click()
  await page.getByRole("link", { name: "Back" }).click()
  await page.getByRole("link", { name: "Ferney" }).click()
  await page.getByRole("link", { name: "Memory" }).click()
  await expect(page.getByText("- Lives in Kyoto")).toBeVisible()
  await page.getByRole("link", { name: "Back" }).click()
  await page.getByRole("link", { name: "Back" }).click()
  await expect(page.getByRole("navigation", { name: "Administration" })).toBeVisible()
  await page.goto("/admin/agents/00000000-0000-4000-8000-000000000000/memory")
  await expect(page.getByText("Nothing at this address")).toBeVisible()
  await phone.close()
})
