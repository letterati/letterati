import { expect, type Page } from "@playwright/test"

import { ask } from "./ears"

/** Opens the page of an agent, from the side of the administration. */
export async function administer(page: Page, name: string) {
  await page.goto("/admin")
  const side = page.getByRole("navigation", { name: "Administration" })
  await side.getByRole("link", { name }).click()
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible()
}

/** The list of models for a use, on the page of all or on an agent's. */
export function modelsFor(
  page: Page,
  use: "Conversations" | "Private chats with others" | "Web search" | "Voice to text",
) {
  const list = page.getByRole("region", { name: use, exact: true })
  const adder = list.getByRole("combobox", { name: "Add a model" })
  const rows = list.getByRole("listitem")
  return {
    list,
    rows,
    adder,
    press: (name: string) => list.getByRole("button", { name, exact: true }),
    /** Adds one by its name, as the last. */
    async add(name: string) {
      await adder.fill(name)
      // A compatible provider may have one of any name, and stands behind the others.
      await page.getByRole("option", { name, exact: true }).first().click()
      await expect(rows.last()).toContainText(name)
    },
  }
}

/** Gives an agent one model of its own to talk with, of those that openRouter has, or
 * without a name the default ones, and opens its page. */
export async function giveModel(page: Page, name: string, model?: string) {
  await administer(page, name)
  const agentId = new URL(page.url()).pathname.split("/").at(-1)!
  await ask(page, "SetModels", {
    agentId,
    usage: "chat",
    list: model && { models: [{ provider: "openrouter", model: `birds/${model}` }] },
  })
  const { list, rows } = modelsFor(page, "Conversations")
  if (model) await expect(rows).toHaveText([new RegExp(model)])
  else
    await expect(list.getByRole("button", { name: "Default", exact: true })).toHaveAttribute(
      "aria-pressed",
      "true",
    )
}

// The button that sends off the form of a machine reached over SSH. The card of Kibotos Cloud on
// the same page has a "Connect" of its own.
export const ofMachine = (page: Page) =>
  page
    .locator("form", { has: page.getByLabel("Host") })
    .getByRole("button", { name: "Connect", exact: true })
