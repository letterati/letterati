import { expect, type Page, test } from "@playwright/test"

import { connected } from "./openrouter"

// Ferney and Voltaire are there. Ferney writes something down, and Voltaire
// never has.

const edit = (memory: string, from: string, to: string): [string, object] => [
  "edit_memory",
  { memory, old_text: from, new_text: to },
]
const part = (page: Page, name: string) =>
  page.getByRole("main").getByRole("region", { name, exact: true })

test("what an agent keeps is shown to the owner, and only the public part in the front", async ({
  page,
}) => {
  const asked: string[] = []
  page.on("request", (r) => asked.push(r.url()))
  const provider = await connected(page)
  provider.will(
    {
      calls: [
        edit("private", "", "- Can’t have peanuts\n- Lives in Oslo"),
        edit("note:A diet", "", "Tea"),
      ],
    },
    {
      calls: [edit("private", "Oslo", "Kyoto"), edit("note:A trip", "", "24 December\n**early**")],
    },
    { calls: [edit("note:A diet", "Tea", ""), ["say", { text: "I see." }]] },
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
  // What there is, what is in one of it, and what each version changed.
  const all = part(page, "Memory")
  const past = part(page, "All versions")
  const kept = part(page, "Private memory")
  await expect(kept.getByRole("listitem")).toHaveText(["Can’t have peanuts", "Lives in Kyoto"])
  await expect(past.getByRole("link")).toHaveText([
    /Version 2.*Latest.*Lives in Oslo.*Lives in Kyoto/,
    /Version 1.*Can’t have peanuts/,
  ])
  await past.getByRole("link", { name: "Version 2" }).click()
  await expect(kept.getByRole("deletion")).toHaveText("- Lives in Oslo")
  await expect(kept.getByRole("insertion")).toHaveText("- Lives in Kyoto")
  await past.getByRole("link", { name: "Version 1" }).click()
  await expect(kept.getByRole("listitem")).toHaveText(["Can’t have peanuts", "Lives in Oslo"])

  await all.getByRole("link", { name: "Public memory" }).click()
  await expect(part(page, "Public memory")).toContainText("Written by you")
  await expect(part(page, "Public memory")).toContainText("Sign nobody up unasked.")
  await all.getByRole("link", { name: "A trip" }).click()
  await expect(part(page, "A trip").getByRole("strong")).toHaveText("early")
  // Of one that is gone it shows what it was, and then that it was deleted.
  await part(page, "Deleted notes").getByRole("link", { name: "A diet" }).click()
  const gone = part(page, "A diet")
  await expect(gone.getByText("Tea")).toBeVisible()
  await past.getByRole("link", { name: "Version 2" }).click()
  await expect(gone.getByRole("deletion")).toHaveText("Tea")
  await gone.getByRole("button", { name: "Full text" }).click()
  await expect(gone.getByText("No text.")).toBeVisible()
  await expect(page.getByRole("main").getByRole("textbox")).toHaveCount(0)

  // And from a version to the step that made it.
  await gone.getByRole("link", { name: "Show in the timeline" }).click()
  await expect(
    page
      .getByRole("region", { name: /^Step \d+$/ })
      .getByRole("heading", { name: "edit_memory" })
      .first(),
  ).toBeVisible()
  provider.close()
})
