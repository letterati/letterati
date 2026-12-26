import { expect, type Locator, type Page } from "@playwright/test"

type Tab = "Changes" | "Edits" | "Files" | "Terminal" | "Details"

const icon = (page: Page) => page.getByRole("button", { name: "Side pane", exact: true })
export const pane = (page: Page) => page.getByRole("complementary", { name: "Side pane" })

/** What its chosen tab shows. The others keep what they had, unseen. */
export const panel = (page: Page) => pane(page).getByRole("tabpanel")

/** Opens the pane beside the room, where it is not open yet, and turns to one of
 * its tabs. */
export async function open(page: Page, tab?: Tab): Promise<Locator> {
  if (!(await pane(page).isVisible())) await icon(page).click()
  await expect(pane(page)).toBeVisible()
  if (tab) await pane(page).getByRole("tab", { name: tab, exact: true }).click()
  return pane(page)
}

/** Shuts it with the button that opened it. */
export async function shut(page: Page) {
  await icon(page).click()
  await expect(pane(page)).toBeHidden()
}

/** Shows who can be brought into the room. */
export async function inviting(page: Page) {
  const button = pane(page).getByRole("button", { name: "Invite", exact: true }).first()
  if ((await button.getAttribute("aria-expanded")) === "false") await button.click()
}
