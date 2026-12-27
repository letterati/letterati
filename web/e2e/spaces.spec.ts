import { expect, type Page, test } from "@playwright/test"

import { ofMachine } from "./admin"
import { machine } from "./machine"

// Ferney and Voltaire are there. The machine is the one `mise run test-ssh`
// starts, with a user of this test's own.
const { hostname: host, port } = new URL(process.env.LETTERATI_TEST_SSH_URL!)
const there = machine(host)
const { user, run } = there

test.beforeAll(() => there.begin())
test.afterAll(({ request, baseURL }) => there.end(request, baseURL!))

const part = (page: Page, name: string) => page.getByRole("region", { name })
const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true })
/** The commands the page shows, each beside its button. */
const commands = (page: Page) =>
  page.locator("code").filter({ has: page.locator("xpath=../button") })

test("a machine is connected in the steps the page shows", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"])
  await page.goto("/admin/models")
  await page.getByRole("link", { name: "Spaces" }).click()
  await expect(page.getByText("A Space is a place for your agents")).toBeVisible()

  await button(page, "Connect a machine").click()
  await expect(page.getByLabel("Host")).toBeFocused()
  await page.getByLabel("Host").fill(`ssh://${host}`)
  await page.getByLabel("Port").fill("ssh")
  await ofMachine(page).click()
  await expect(page.getByText("Only a name or an address")).toBeVisible()
  await page.getByLabel("Host").fill(host)
  await expect(page.getByLabel("Name")).toHaveValue(host)
  await ofMachine(page).click()
  await expect(page.getByText("A port is between")).toBeVisible()
  await button(page, "Not now").click()
  await button(page, "Connect a machine").click()
  await page.getByLabel("Host").fill(host)
  await page.getByLabel("Port").fill(port)
  await page.getByLabel("Login user").fill(user)
  await ofMachine(page).click()
  const state = part(page, "State")
  await expect(state.getByText("Confirm fingerprint")).toBeVisible()
  const printed = await state.getByText(/^SHA256:/).innerText()
  expect(run(await commands(page).nth(1).innerText())).toContain(` ${printed} `)
  await button(page, "It’s the same, confirm").click()

  await expect(state.getByText("Key not accepted")).toBeVisible()
  await expect(state.getByText(/^Next try in|^Trying again/)).toBeVisible()
  await button(page, "Copy").first().click()
  await expect(button(page, "Copied")).toBeVisible()
  const command = await page.evaluate(() => navigator.clipboard.readText())
  await expect(commands(page).first()).toHaveText(command)
  run(command)
  await button(page, "Try now").click()
  await expect(state.getByText("Connected")).toBeVisible()
  await expect(part(page, "Machine").getByText(`${user} · not an administrator`)).toBeVisible()
  await expect(part(page, "Settings").getByText(printed)).toBeVisible()
})
