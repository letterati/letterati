import { devices, expect, type Page, test } from "@playwright/test"

import { kibotos } from "./kibotos"
import { session } from "./session"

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

async function enter(page: Page, value: string) {
  await account(page).getByLabel("API key").fill(value)
  await account(page).getByRole("button", { name: "Connect" }).click()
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

test("the account takes one key, and says why not another", async ({ page }) => {
  await page.goto("/admin/spaces")
  await expect(button(page, "New machine in Kibotos Cloud")).toHaveCount(0)
  await account(page).getByRole("button", { name: "Connect" }).click()
  await expect(account(page).getByLabel("API key")).toBeFocused()
  await expect(account(page).getByText("read and write Workspaces")).toBeVisible()
  await expect(account(page).getByRole("link", { name: "Get a key" })).toHaveAttribute(
    "href",
    "https://docs.kibo.to/en/docs/docs/authentication/",
  )
  await enter(page, "kb_wrong")
  await expect(account(page).getByText("refuses this key. It may have expired.")).toBeVisible()
  await enter(page, await cloud.key("workspaces:read"))
  await expect(account(page).getByText("lacks the permission to write")).toBeVisible()
  await enter(page, key)
  await expect(account(page).getByText("Connected")).toBeVisible()
  await expect(button(page, "New machine in Kibotos Cloud")).toBeVisible()
  expect(await page.content()).not.toContain(key)
})

test("a machine needs only a name, and goes on when it is told to", async ({ page }) => {
  await cloud.hold("creating")
  await page.goto("/admin/spaces")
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

  await settings.getByRole("button", { name: "Disable" }).click()
  await expect(state(page).getByText("You disabled it")).toBeVisible()
  await state(page).getByRole("button", { name: "Enable" }).click()
  await connectedThere(page)
})

test("no page starts a machine that is stopped, but a button does", async ({ page }) => {
  const uses = await stopped(page)
  await open(page, "Greenhouse")
  await expect(state(page).getByText("It starts when it is needed.")).toBeVisible()
  await page.goto("/rooms/new")
  await button(page, "Codex").click()
  await expect(page.getByText("Greenhouse is stopped.")).toBeVisible()
  await page.getByRole("button", { name: /^Where it works/ }).click()
  await expect(button(page, "Start")).toBeVisible()
  expect(uses).toEqual([])
  await button(page, "Start").click()
  await expect(page.getByText("Codex is not installed on Greenhouse.").first()).toBeVisible()
  expect(uses[0]).toBe("StartSpace")
  // Nobody logs in there.
  await expect(page.getByText("kibo, the command line tool")).toBeVisible()
})

test("a new agent can get its machine there", async ({ page }) => {
  await page.goto("/rooms/new")
  const letter = page.getByRole("link", { name: "New agent" })
  await letter.click()
  const machine = page.getByRole("switch", { name: "Give it a machine of its own" })
  await expect(machine).toHaveAccessibleName(/A container on this computer/)
  await page.goto("/admin/spaces")
  await expect(account(page).getByRole("button", { name: "Container" })).toHaveAttribute(
    "aria-pressed",
    "true",
  )
  await account(page).getByRole("button", { name: "Kibotos Cloud" }).click()
  await expect(account(page).getByRole("button", { name: "Kibotos Cloud" })).toHaveAttribute(
    "aria-pressed",
    "true",
  )
  await page.goto("/rooms/new")
  await letter.click()
  await expect(machine).toHaveAccessibleName(/In Kibotos Cloud, billed by Kibotos/)
})

test("a machine that is gone is made anew only when that is said", async ({ page }) => {
  await open(page, "Greenhouse")
  const id = await part(page, "Machine").getByText(/^wks_/).innerText()
  await cloud.lose(id)
  await expect(state(page).getByText("Machine not found")).toBeVisible({ timeout: 60_000 })
  await expect(state(page).getByRole("link", { name: "Change key" })).toBeVisible()
  await state(page).getByRole("button", { name: "Make a new machine" }).click()
  await expect(state(page).getByText("The new machine is empty")).toBeVisible()
  await state(page).getByRole("button", { name: "Make a new machine" }).click()
  await connectedThere(page)
  await expect(part(page, "Machine").getByText(/^wks_/)).not.toHaveText(id)
})

test("on a phone everything is in reach", async ({ browser, baseURL }) => {
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const page = await phone.newPage()
  const fits = async () => {
    const { small, wide } = await page.getByRole("main").evaluate((main) => ({
      small: [...main.querySelectorAll("a, button, input:not([role=switch]), textarea")]
        .filter((e) => e.getBoundingClientRect().height < 44)
        .map((e) => e.outerHTML),
      wide: document.documentElement.scrollWidth > innerWidth,
    }))
    // A link to somewhere else stands within a line of text.
    expect(small.filter((html) => !html.includes('target="_blank"'))).toEqual([])
    expect(wide).toBe(false)
  }
  await page.goto("/admin/spaces")
  await account(page).getByRole("button", { name: "Change key" }).click()
  await fits()
  await button(page, "New machine in Kibotos Cloud").click()
  await button(page, "More").click()
  await expect(button(page, "TEST-1")).toBeVisible()
  await fits()
  await open(page, "Greenhouse")
  await fits()
  await phone.close()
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
