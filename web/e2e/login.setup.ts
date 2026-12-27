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
})

test("with a passkey one logs in without a code", async ({ page }) => {
  const browser = await page.context().newCDPSession(page)
  await browser.send("WebAuthn.enable")
  await browser.send("WebAuthn.addVirtualAuthenticator", {
    options: {
      protocol: "ctap2",
      transport: "internal",
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
    },
  })
  await page.goto("/settings")
  await login(page, loginCode())
  await page.getByRole("button", { name: "Add a passkey" }).click()
  await expect(page.getByText("Not used yet")).toBeVisible()

  await page.getByRole("button", { name: "Log out" }).click()
  await expect(page.getByRole("heading", { name: "Log in" })).toBeVisible()
  await page.goto("/settings")
  await page.getByRole("button", { name: "Log in with a passkey" }).click()
  await expect(page.getByText(/^Last used/)).toBeVisible()

  // The others share this core, and find its login page as it is without one.
  await page.getByRole("button", { name: /^More actions/ }).click()
  await page.getByRole("menuitem", { name: "Delete" }).click()
  await page.getByRole("button", { name: "Delete", exact: true }).click()
  await expect(page.getByText(/^Last used/)).toHaveCount(0)
  await expect(page.getByRole("button", { name: "Add a passkey" })).toBeEnabled()
  await page.context().storageState({ path: session })
})
