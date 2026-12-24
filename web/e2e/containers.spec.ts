import { execFileSync } from "node:child_process"

import { devices, expect, type Page, test } from "@playwright/test"

import { connected } from "./openrouter"
import { session } from "./session"

// Ferney came with a machine of its own, on this Docker, made by the keeper
// that playwright.config.ts starts.
test.describe.configure({ mode: "serial" })

const part = (page: Page, name: string) => page.getByRole("region", { name })
const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true })
const connectedThere = (page: Page) =>
  expect(part(page, "State").getByText("Connected")).toBeVisible({ timeout: 60_000 })

/** What the page calls the container of its Space. */
const named = (page: Page) =>
  part(page, "Machine")
    .getByText(/^letterati-test-machine-e2e-/)
    .innerText()
const docker = (...args: string[]) => execFileSync("docker", args, { encoding: "utf8" })
const run = (container: string, script: string) =>
  docker("exec", container, "bash", "-lc", script).trim()

test("the machine of the first letter is there, and its agent works on it", async ({ page }) => {
  await page.goto("/admin/spaces")
  const row = page.getByRole("main").getByRole("link", { name: "Ferney" })
  await expect(row).toContainText("Container")
  await row.click()
  await connectedThere(page)
  const holder = page.getByRole("group", { name: "Ferney", exact: true })
  await expect(holder.getByText("Exclusive · Main Space")).toBeVisible()
  const container = await named(page)

  const provider = await connected(page)
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  provider.will(
    {
      calls: [
        [
          "run_command",
          {
            command: "echo seeds > garden",
            directory: null,
            input: null,
            keep_input: null,
            timeout: null,
            wait: 100,
            space: null,
          },
        ],
      ],
    },
    { calls: [["say", { text: "Sown." }]] },
  )
  await page.getByRole("textbox").fill("Sow something.")
  await page.getByRole("textbox").press("Enter")
  await expect(page.getByRole("log").getByText("Sown.")).toBeVisible()
  expect(run(container, "cat ~/garden")).toBe("seeds")
  provider.close()
})

test("one is made with a name alone, stopped, rebuilt and deleted", async ({ page }) => {
  await page.goto("/admin/spaces")
  await button(page, "New container").click()
  await expect(page.getByLabel("Name")).toBeFocused()
  await expect(page.getByLabel("Host")).toHaveCount(0)
  await button(page, "Make it").click()
  await expect(page.getByLabel("Name")).toHaveAttribute("aria-invalid", "true")
  await page.getByLabel("Name").fill("Workshop")
  // The computer's networks change as it is made, and a browser may drop what
  // the page is asking for then. The page has to get there all the same.
  const drop = { times: 1 }
  await page.route("**/ListSpaces", (route) => route.abort(), drop)
  await page.route(/admin\.spaces\._spaceId.*\.js$/, (route) => route.abort(), drop)
  await button(page, "Make it").click()
  await expect(page.getByRole("heading", { name: "Workshop", level: 1 })).toBeVisible()
  await connectedThere(page)
  const container = await named(page)
  run(container, "echo stays > ~/kept && sudo touch /opt/goes")

  const settings = part(page, "Settings")
  await expect(settings.getByText("key pair")).toHaveCount(0)
  await settings.getByRole("button", { name: "Stop", exact: true }).click()
  await expect(part(page, "State").getByText("You stopped it. What is in it stays.")).toBeVisible()
  await settings.getByRole("button", { name: "Start", exact: true }).click()
  await connectedThere(page)
  expect(run(container, "cat ~/kept; ls /opt/goes")).toBe("stays\n/opt/goes")

  const before = docker("inspect", "--format", "{{.Id}}", container)
  await settings.getByRole("button", { name: "Rebuild", exact: true }).click()
  await expect(settings.getByText("Only the home directory stays.")).toBeVisible()
  await settings.getByRole("button", { name: "Rebuild Workshop" }).click()
  await expect
    .poll(
      () => {
        try {
          return docker("inspect", "--format", "{{.Id}}", container)
        } catch {
          // It is gone and not made again yet.
          return before
        }
      },
      { timeout: 60_000 },
    )
    .not.toBe(before)
  await connectedThere(page)
  expect(run(container, "cat ~/kept; ls /opt")).toBe("stays")

  await settings.getByRole("button", { name: "Delete this Space" }).click()
  await expect(settings.getByText("deleted with everything in it, files too")).toBeVisible()
  await settings.getByRole("button", { name: "Delete Workshop" }).click()
  await expect(page).toHaveURL("/admin/spaces")
  await expect(page.getByRole("main").getByRole("link", { name: "Workshop" })).toHaveCount(0)
  await expect
    .poll(() => docker("ps", "-aq", "--filter", `name=^${container}$`), { timeout: 30_000 })
    .toBe("")
})

test("on a phone everything is in reach, and none is left", async ({ browser, baseURL }) => {
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const page = await phone.newPage()
  await page.goto("/admin/spaces")
  await button(page, "New container").click()
  await expect(page.getByLabel("Name")).toBeVisible()
  await button(page, "Not now").click()
  await page.getByRole("main").getByRole("link", { name: "Ferney" }).click()
  const settings = part(page, "Settings")
  await settings.getByRole("button", { name: "Rebuild", exact: true }).click()
  const small = await page
    .getByRole("main")
    .evaluate((main) =>
      [...main.querySelectorAll("a, button, input, textarea")]
        .filter((e) => e.getBoundingClientRect().height < 44)
        .map((e) => e.outerHTML),
    )
  expect(small).toEqual([])
  await settings.getByRole("button", { name: "Delete this Space" }).click()
  await settings.getByRole("button", { name: "Delete Ferney" }).click()
  await expect(page.getByText("A Space is a place for your agents")).toBeVisible()
  await phone.close()
})
