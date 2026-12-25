import { expect, type Page } from "@playwright/test"

/** Opens the page of an agent from the conversation with it. */
export async function visit(page: Page, name: string) {
  await page.goto("/")
  // The row also says whether the agent works, and what is unread.
  const row = new RegExp(`^${name}`)
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: row }).click()
  await page.getByRole("link", { name: `${name}’s page` }).click()
  await expect(page).toHaveURL(/\/agents\/[0-9a-f-]{36}\/profile$/)
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible()
}

/** Gives the Space whose page is open to an agent, which is done on the page of
 * that agent. */
export async function give(page: Page, name: string, way: "Exclusive" | "Authorized") {
  await page.getByRole("link", { name: `Give to ${name}` }).click()
  await page.getByRole("button", { name: new RegExp(`^${way}`) }).click()
  const yes = page.getByRole("button", { name: `Give to ${name}` })
  await yes.click()
  await expect(yes).toHaveCount(0)
}
