import { execFileSync } from "node:child_process"
import { randomBytes } from "node:crypto"

import { expect, type Page, test } from "@playwright/test"

import { ofMachine } from "./admin"

// Ferney and Voltaire are there. The machine is the one `mise run test-ssh`
// starts, with a user of this test's own.
test.describe.configure({ mode: "serial" })

const { hostname: host, port } = new URL(process.env.LETTERATI_TEST_SSH_URL!)
const user = `ws${randomBytes(4).toString("hex")}`

const root = (script: string) =>
  execFileSync("docker", ["exec", "letterati-test-ssh", "sh", "-c", script], { encoding: "utf8" })
/** Runs what the page says is to be run there. */
const run = (command: string) =>
  execFileSync("docker", ["exec", "letterati-test-ssh", "su", "-", user, "-c", command], {
    encoding: "utf8",
  })

test.beforeAll(() => {
  root(`useradd --create-home --shell /bin/bash ${user} && passwd -d ${user}`)
})
test.afterAll(() => {
  root(`pkill -KILL -u ${user}; sleep 0.2; userdel --force --remove ${user}`)
})

const part = (page: Page, name: string) => page.getByRole("region", { name })
const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true })
/** The commands the page shows, each beside its button. */
const commands = (page: Page) =>
  page.locator("code").filter({ has: page.locator("xpath=../button") })

async function add(page: Page, name = host) {
  await button(page, "Connect a machine").click()
  await page.getByLabel("Host").fill(host)
  await page.getByLabel("Port").fill(port)
  await page.getByLabel("Login user").fill(user)
  if (name !== host) await page.getByLabel("Name").fill(name)
  await ofMachine(page).click()
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible()
  await expect(button(page, "It’s the same, confirm")).toBeVisible()
}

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
  await add(page)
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

test("a deleted Space leaves the machine free, if it could be reached", async ({ page }) => {
  const settings = part(page, "Settings")
  await page.goto("/admin/spaces")
  await page.getByRole("link", { name: host }).click()
  await settings.getByRole("button", { name: "Delete this Space" }).click()
  await settings.getByRole("button", { name: `Delete ${host}` }).click()
  await expect(page).toHaveURL("/admin/spaces")
  await expect(page.getByText("A Space is a place for your agents")).toBeVisible()
  expect(root(`ls -A /home/${user}/.letterati`)).not.toContain("registration")

  await add(page, "Again")
  run(await commands(page).first().innerText())
  await button(page, "It’s the same, confirm").click()
  await expect(part(page, "State").getByText("Connected")).toBeVisible()
  await settings.getByRole("button", { name: "Disconnect" }).click()
  await expect(part(page, "State").getByText("You disconnected it.")).toBeVisible()
  await settings.getByRole("button", { name: "Delete this Space" }).click()
  await expect(settings.getByText("Letterati can’t end commands and terminals there")).toBeVisible()
  await settings.getByRole("button", { name: "Delete Again" }).click()
  await expect(page.getByText("Again is deleted, but its machine was not")).toBeVisible()

  await add(page, "Once more")
  run(await commands(page).first().innerText())
  await button(page, "It’s the same, confirm").click()
  await expect(part(page, "State").getByText("Registered elsewhere")).toBeVisible()
  run(await commands(page).first().innerText())
  await button(page, "Try now").click()
  await expect(part(page, "State").getByText("Connected")).toBeVisible()
  await settings.getByRole("button", { name: "Delete this Space" }).click()
  await settings.getByRole("button", { name: "Delete Once more" }).click()
  await expect(page.getByText("A Space is a place for your agents")).toBeVisible()
})
