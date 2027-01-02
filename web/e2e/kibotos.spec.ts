import { expect, type Page, test } from "@playwright/test"

import { kibotos } from "./kibotos"

// Ferney is awake, and there is no Space. The machines are containers of the keeper
// that playwright.config.ts starts, behind a program that passes for Kibotos Cloud.
test.describe.configure({ mode: "serial" })

let cloud: Awaited<ReturnType<typeof kibotos>>
let key: string
test.beforeAll(async () => {
  cloud = await kibotos()
  key = await cloud.key()
})
test.afterAll(() => cloud.close())

const part = (page: Page, name: string) => page.getByRole("region", { name })
const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true })
const account = (page: Page) => page.getByRole("group", { name: "Kibotos Cloud" })
const state = (page: Page) => part(page, "State")
const connectedThere = (page: Page) =>
  expect(state(page).getByText("Connected", { exact: true })).toBeVisible({ timeout: 60_000 })
const row = (page: Page, name: string) => page.getByRole("main").getByRole("link", { name })

async function open(page: Page, name: string) {
  await page.goto("/admin/spaces")
  await row(page, name).click()
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible()
}

/** Shows a machine as if nobody had used it for long. How it comes to that,
 * internal/space tests with a clock of its own. */
async function stopped(page: Page) {
  let asleep = true
  await page.route("**/ListSpaces", async (route) => {
    const response = await route.fetch()
    const json = await response.json()
    if (asleep)
      for (const space of json.spaces) {
        space.state = "SPACE_STATE_STOPPED"
        delete space.connectedAt
        delete space.machine
      }
    await route.fulfill({ response, json })
  })
  /** What the pages ask for that a stopped machine would start for. */
  const uses: string[] = []
  page.on("request", (request) => {
    const what = new URL(request.url()).pathname.split("/").at(-1)!
    if (["StartSpace", "LookAround", "ListDirectories"].includes(what)) uses.push(what)
    if (what === "StartSpace") asleep = false
  })
  return uses
}

test("a machine needs only a name, and goes on when it is told to", async ({ page }) => {
  await cloud.hold("creating")
  await page.goto("/admin/spaces")
  await account(page).getByRole("button", { name: "Connect" }).click()
  await account(page).getByLabel("API key").fill(key)
  await account(page).getByRole("button", { name: "Connect" }).click()
  await expect(account(page).getByText("Connected")).toBeVisible()
  expect(await page.content()).not.toContain(key)
  await button(page, "New machine in Kibotos Cloud").click()
  await expect(page.getByLabel("Host")).toHaveCount(0)
  await button(page, "Make it").click()
  await expect(page.getByLabel("Name")).toHaveAttribute("aria-invalid", "true")
  await page.getByLabel("Name").fill("Greenhouse")
  await button(page, "More").click()
  await expect(button(page, "TEST-1")).toHaveAttribute("aria-pressed", "true")
  await button(page, "TEST-2").click()
  await page.getByLabel("CPUs").fill("many")
  await button(page, "Make it").click()
  await expect(page.getByText("There is no machine of this size.")).toBeVisible()
  await page.getByLabel("CPUs").fill("4")
  await button(page, "Make it").click()

  await expect(page.getByRole("heading", { name: "Greenhouse", level: 1 })).toBeVisible()
  await expect(state(page).getByText("Being prepared")).toBeVisible()
  await cloud.go()
  await connectedThere(page)
  const machine = part(page, "Machine")
  await expect(machine.getByText("4 vCPU · 4 GB memory · 20 GB disk")).toBeVisible()
  await expect(machine.getByText("test-2")).toBeVisible()

  const settings = part(page, "Settings")
  await expect(settings.getByText("key pair")).toHaveCount(0)
  await expect(button(page, "Rebuild")).toHaveCount(0)
  await settings.getByText("Keep running").click()
  await expect(state(page).getByText("Always running")).toBeVisible()
  await page.reload()
  await expect(settings.getByRole("switch", { name: "Keep running" })).toBeChecked()

  await state(page).getByRole("button", { name: "Disable" }).click()
  await expect(state(page).getByText("You disabled it")).toBeVisible()
  await state(page).getByRole("button", { name: "Enable" }).click()
  await connectedThere(page)
})

test("a machine that is stopped starts for whoever chooses to work there", async ({ page }) => {
  const uses = await stopped(page)
  await open(page, "Greenhouse")
  await expect(state(page).getByText("It starts when it is needed.")).toBeVisible()
  await page.goto("/rooms/new")
  await expect(button(page, "Codex")).toBeVisible()
  expect(uses).toEqual([])
  await button(page, "Codex").click()
  await expect.poll(() => uses[0]).toBe("StartSpace")
  await page.getByRole("button", { name: /^Where it works/ }).click()
  // Nobody has to wait for it with their hands.
  await page.getByRole("option", { name: /Greenhouse/ }).click()
  await page.getByRole("option", { name: /^Work here/ }).click()
  await expect(page.getByText("Codex is not installed on Greenhouse.")).toBeVisible()
  await button(page, "See the steps").click()
  await expect(page.getByRole("link", { name: "Install Codex" })).toBeVisible()
})

test("the account goes after the machines, or with a word that they are given up", async ({
  page,
}) => {
  await page.goto("/admin/spaces")
  const disconnect = () => account(page).getByRole("button", { name: "Disconnect", exact: true })
  await disconnect().click()
  await expect(account(page).getByText("Delete them before you disconnect.")).toBeVisible()
  await expect(account(page).getByRole("button", { name: /^Disconnect/ })).toHaveCount(0)

  await open(page, "Greenhouse")
  await cloud.kill(key)
  const settings = part(page, "Settings")
  await settings.getByRole("button", { name: "Delete this Space" }).click()
  await expect(settings.getByText("The machine is deleted in Kibotos Cloud")).toBeVisible()
  await settings.getByRole("button", { name: "Delete Greenhouse" }).click()
  await expect(page).toHaveURL("/admin/spaces")
  await expect(row(page, "Greenhouse")).toHaveCount(0)
  await expect(account(page).getByText("not yet confirmed as deleted: 1")).toBeVisible()

  await disconnect().click()
  await expect(account(page).getByText("They may still be in Kibotos")).toBeVisible()
  await expect(account(page).getByRole("link")).toHaveAttribute("href", "https://dash.kibo.to")
  await account(page).getByRole("button", { name: "Disconnect all the same" }).click()
  await expect(account(page).getByRole("button", { name: "Connect" })).toBeVisible()
  await expect(button(page, "New machine in Kibotos Cloud")).toHaveCount(0)
})
