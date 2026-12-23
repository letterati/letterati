import { expect, type Page, test } from "@playwright/test"

import { loginCode, session } from "./session"

test.describe.configure({ mode: "serial" })

async function login(page: Page, code: string) {
  await page.getByLabel("Login code").fill(code)
  await page.getByRole("button", { name: "Log in" }).click()
}

test("a wrong code says so, a right one opens the page that was asked for", async ({ page }) => {
  await page.goto("/settings")
  await expect(page.getByLabel("Login code")).toBeFocused()
  await login(page, "0000-0000-0000")
  await expect(page.getByText("This code is wrong")).toBeVisible()

  await login(page, loginCode().toLowerCase())
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible()
  await page.reload()
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible()
  await page.context().storageState({ path: session })
})

test("tabs log in together, and logging out closes them all", async ({ page, context }) => {
  const other = await context.newPage()
  await other.goto("/settings")
  await page.goto("/settings")
  await login(page, loginCode())
  await expect(other.getByRole("heading", { name: "Settings" })).toBeVisible()

  await page.getByRole("button", { name: "Log out" }).click()
  await expect(page.getByLabel("Login code")).toBeVisible()
  await expect(other.getByLabel("Login code")).toBeVisible()
})
