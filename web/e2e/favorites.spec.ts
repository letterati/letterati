import { expect, test } from "@playwright/test"

// It begins with what Ferney said last in the test of the timeline: one question, one
// answer, and what it did in between.

test("an exchange is kept from the chat, read again with its steps, and given up", async ({
  page,
}) => {
  await page.goto("/")
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  const answer = page
    .getByRole("log")
    .locator("[data-event]")
    .filter({ hasText: "They hoot at night." })
  const add = { name: "Add to favorites" }
  const remove = { name: "Remove from favorites" }
  await answer.hover()
  await answer.getByRole("button", add).click()
  await expect(answer.getByRole("button", remove)).toBeVisible()

  await page.goto(`${new URL(page.url()).pathname}/profile`)
  await page
    .getByRole("region", { name: "Favorites" })
    .getByRole("link", { name: "1 exchange" })
    .click()
  const main = page.getByRole("main")
  await expect(main.getByText("What do owls do?")).toBeVisible()
  await expect(main.getByText("They hoot at night.")).toBeVisible()
  await main.getByRole("button", { name: "Steps" }).click()
  const wake = main.getByRole("region", { name: "Your message" })
  await expect(wake.getByRole("button", { name: "edit_memory" })).toHaveCount(2)

  // Given up, it stays until one leaves the page, and can be had back.
  await main.getByRole("button", remove).click()
  await expect(wake).toHaveCount(0)
  await expect(main.getByText("They hoot at night.")).toBeVisible()
  await main.getByRole("button", add).click()
  await expect(main.getByRole("button", { name: "Steps" })).toBeVisible()
  await page.reload()
  await main.getByRole("button", remove).click()
  await expect(main.getByRole("button", add)).toBeVisible()
  await expect(async () => {
    await page.reload()
    await expect(main.getByText("There are no favorites yet.")).toBeVisible({ timeout: 1_000 })
  }).toPass()
})
