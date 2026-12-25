import { expect, type Page } from "@playwright/test"

/** Opens the page of an agent, from the side of the administration. */
export async function administer(page: Page, name: string) {
  await page.goto("/admin")
  const side = page.getByRole("navigation", { name: "Administration" })
  await side.getByRole("link", { name }).click()
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible()
}

/** Gives an agent a model of its own on its page. */
export async function giveModel(page: Page, name: string, model: string) {
  await administer(page, name)
  const choice = page.getByRole("combobox", { name: "Model", exact: true })
  await choice.click()
  await page.getByRole("option", { name: model, exact: true }).click()
  await expect(choice).toHaveValue(model)
}

// The button that sends off the form of a machine reached over SSH. The card of Kibotos Cloud on
// the same page has a "Connect" of its own.
export const ofMachine = (page: Page) =>
  page
    .locator("form", { has: page.getByLabel("Host") })
    .getByRole("button", { name: "Connect", exact: true })
