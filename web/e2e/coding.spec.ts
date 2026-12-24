import { execFileSync } from "node:child_process"
import { randomBytes } from "node:crypto"

import { devices, expect, type Page, test } from "@playwright/test"

import { installCodingAgents, removeCodingAgents, setCodingAgents } from "./coding"
import { session } from "./session"

// Ferney and Voltaire are awake, and no machine is connected. The coding
// agents on it are the program of internal/codingagent/driver/fake, which does
// what it is told, one instruction on each line.
test.describe.configure({ mode: "serial" })

const { hostname: host, port } = new URL(process.env.LETTERATI_TEST_SSH_URL!)
const user = `wc${randomBytes(4).toString("hex")}`

const root = (script: string) =>
  execFileSync("docker", ["exec", "letterati-test-ssh", "sh", "-c", script], { encoding: "utf8" })
const run = (command: string) =>
  execFileSync("docker", ["exec", "letterati-test-ssh", "su", "-", user, "-c", command], {
    encoding: "utf8",
  })

test.beforeAll(() => {
  root(`useradd --create-home --shell /bin/bash ${user} && passwd -d ${user}`)
  run("mkdir -p code/letters code/plants code/letters/.git")
})
test.afterAll(() => {
  root(`pkill -KILL -u ${user}; sleep 0.2; userdel --force --remove ${user}`)
})

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true })
const side = (page: Page) => page.getByRole("navigation", { name: "Main" })
const box = (page: Page) => page.locator("form textarea")
const log = (page: Page) => page.getByRole("log")
/** The line of each turn, which opens it. */
const turns = (page: Page) =>
  log(page).getByRole("button", { name: /^(Codex|Claude Code|Antigravity).*steps?/ })
const step = (page: Page, name: string | RegExp) => log(page).getByRole("button", { name })
const directory = (page: Page) => page.getByRole("combobox", { name: "Directory" })

async function say(page: Page, ...lines: string[]) {
  await box(page).fill(lines.join("\n"))
  await box(page).press("Enter")
}

async function open(page: Page, who: string, where: string, ...lines: string[]) {
  await page.goto("/rooms/new")
  await button(page, who).click()
  await directory(page).fill(where)
  await directory(page).press("Escape")
  await say(page, ...lines)
  await expect(page).toHaveURL(/\/rooms\/[0-9a-f-]{36}$/)
}

test("the coding agents are there once a machine is", async ({ page }) => {
  await page.goto("/rooms/new")
  await expect(button(page, "Ferney")).toBeVisible()
  await expect(button(page, "Codex")).toHaveCount(0)
  await page.goto("/admin/spaces")
  await button(page, "Connect a machine").click()
  await page.getByLabel("Host").fill(host)
  await page.getByLabel("Port").fill(port)
  await page.getByLabel("Login user").fill(user)
  await page.getByLabel("Name").fill("Workshop")
  await button(page, "Connect").click()
  await button(page, "It’s the same, confirm").click()
  run(
    await page
      .locator("code")
      .filter({ has: page.locator("xpath=../button") })
      .first()
      .innerText(),
  )
  await button(page, "Try now").click()
  await expect(page.getByText("Connected", { exact: true })).toBeVisible()
})

test("what is missing on the machine is said, with what to run there", async ({ page }) => {
  await page.goto("/rooms/new")
  await button(page, "Codex").click()
  await expect(page.getByText(/install\.sh/)).toBeVisible()
  setCodingAgents(user, { codex: { signed_out: true } })
  installCodingAgents(user)
  await button(page, "Look again").click()
  await expect(page.getByText("codex login --device-auth")).toBeVisible()
  await say(page, "say Hello")
  await expect(page.getByRole("alert")).toBeVisible()
  await expect(box(page)).toHaveValue("say Hello")
  setCodingAgents(user, { claude: { not_free: true } })
  await button(page, "Look again").click()
  await expect(directory(page)).toBeVisible()

  // It cannot come together with an agent, and nobody is taken away for one.
  const line = page.getByRole("main").getByRole("status").first()
  await expect(line).toHaveText("Choose a directory to work in.")
  await button(page, "Ferney").click({ force: true })
  await expect(line).toHaveText("Codex can’t come together with an agent yet.")
  await expect(page.getByRole("heading", { name: "Codex" })).toBeVisible()
  // Of two programs the one that is pressed takes the place of the other.
  await button(page, "Claude Code").click()
  await expect(page.getByRole("heading", { name: "Claude Code" })).toBeVisible()
  await expect(page.getByRole("button", { name: "Codex", pressed: false })).toBeVisible()
  // The same the other way round, and with the keyboard.
  await button(page, "Claude Code").press("Enter")
  await expect(button(page, "Claude Code")).toBeFocused()
  await button(page, "Ferney").press("Enter")
  await button(page, "Claude Code").press("Enter")
  await expect(line).toHaveText("Claude Code can’t come together with an agent yet.")
  await expect(page.getByRole("heading", { name: "Ferney" })).toBeVisible()
  await button(page, "Ferney").press("Enter")
  await button(page, "Claude Code").press("Enter")
  await page.getByRole("button", { name: "What it works with" }).click()
  await expect(page.getByRole("dialog").getByText("Not possible on that machine")).toBeVisible()
  await expect(page.getByRole("switch")).toBeDisabled()
})

test("a directory is found while one types, and one that is not there opens nothing", async ({
  page,
}) => {
  await page.goto("/rooms/new")
  await button(page, "Codex").click()
  await directory(page).pressSequentially("~/code/")
  await expect(page.getByRole("option")).toHaveText(["letters", "plants"])
  await directory(page).pressSequentially("pl")
  await expect(page.getByRole("option")).toHaveText(["plants"])
  await directory(page).fill("~/code/nowhere")
  await say(page, "say Hello")
  // At the field, and in the line that says what will happen.
  await expect(page.getByText("There is no such directory")).toHaveCount(2)
  await expect(page).toHaveURL("/rooms/new")

  await directory(page).fill("~/code/letters")
  await directory(page).press("Escape")
  await expect(page.getByText("A git repository")).toBeVisible()
  await say(
    page,
    "say On it.",
    "run printf 'one\\ntwo\\n'",
    "edit notes.md First line",
    "say It is **in** [the notes](https://example.org/notes).",
  )
  await expect(page).toHaveURL(/\/rooms\/[0-9a-f-]{36}$/)
  await expect(log(page).getByRole("link", { name: "the notes" })).toHaveAttribute(
    "href",
    "https://example.org/notes",
  )
  expect(run("cat code/letters/notes.md")).toBe("First line\n")

  // The turn is closed until one opens it, and so is each step.
  await expect(log(page).getByText("printf")).toHaveCount(1) // what the user said
  await turns(page).click()
  await step(page, /^Ran printf/).click()
  await expect(log(page).locator("pre", { hasText: "one\ntwo" })).toBeVisible()
  await step(page, /^Created notes\.md/).click()
  await expect(log(page).locator("pre", { hasText: "+First line" })).toBeVisible()
  await page.reload()
  await expect(turns(page)).toHaveAttribute("aria-expanded", "false")
})

test("the next room begins where the last one did", async ({ page }) => {
  await open(page, "Codex", "~/code/letters", "say Hello")
  await expect(log(page).getByRole("article", { name: "Message from Codex" })).toBeVisible()
  await page.goto("/rooms/new")
  await button(page, "Codex").click()
  await expect(directory(page)).toHaveValue("~/code/letters")
})

for (const who of ["Codex", "Claude Code", "Antigravity"])
  test(`${who} asks, and is approved or refused`, async ({ page }) => {
    await open(
      page,
      who,
      "~/code/plants",
      "ask echo watered > a.txt",
      "ask echo cut > b.txt",
      "askedit c.txt grown",
      "say That is all.",
    )
    const asks = page.getByRole("region", { name: new RegExp(who) }).filter({
      has: page.getByRole("button", { name: "Approve", exact: true }),
    })
    await expect(asks.locator("pre", { hasText: "echo watered > a.txt" })).toBeVisible()
    await expect(page.locator("form").getByText("Waits for you")).toBeVisible()
    await expect(side(page).getByText("Waits for you")).toBeVisible()
    expect(run("ls code/plants")).toBe("")
    await button(page, "Approve").click()

    await expect(asks.locator("pre", { hasText: "echo cut > b.txt" })).toBeVisible()
    await button(page, "Refuse").click()
    await page.getByRole("textbox", { name: /^Why not/ }).fill("Let it grow")
    await button(page, "Refuse").click()

    await expect(asks.getByText("+grown")).toBeVisible()
    await button(page, "Approve").click()
    // Codex is told the reason as if the user had said it, and answers that.
    await expect(log(page).getByRole("article", { name: `Message from ${who}` })).toBeVisible()
    await expect(side(page).getByText("Waits for you")).toHaveCount(0)
    expect(run("cd code/plants && cat a.txt c.txt && ls && rm *")).toBe(
      "watered\ngrown\na.txt\nc.txt\n",
    )
    await turns(page).click()
    await step(page, /^You refused echo cut/).click()
    await expect(log(page).getByText("Let it grow").first()).toBeVisible()
  })

test("it hears what is said while it works, and is stopped", async ({ page }) => {
  await open(page, "Codex", "~/code/plants", "run sleep 2", "sleep 600")
  await expect(page.locator("form").getByText("Running sleep 2")).toBeVisible()
  await say(page, "run echo and this")
  await turns(page).click()
  await expect(step(page, /^Ran sleep 2/)).toBeVisible()
  await button(page, "Stop").click()
  await expect(turns(page)).toContainText("Stopped")
  await expect(button(page, "Stop")).toHaveCount(0)
  // It is still the same one.
  await say(page, "say Here again")
  await expect(log(page).getByText("Here again", { exact: true })).toBeVisible()
})

test("a subagent is one line, with its own steps in it", async ({ page }) => {
  await open(
    page,
    "Claude Code",
    "~/code/plants",
    "subagent run echo deep; say Found it",
    "say Good.",
  )
  await expect(log(page).getByText("Good.", { exact: true })).toBeVisible()
  await turns(page).click()
  await expect(step(page, /echo deep/)).toHaveCount(0)
  await step(page, /^Subagent/).click()
  await step(page, /^Ran echo deep/).click()
  await expect(log(page).locator("pre", { hasText: /^deep/ })).toBeVisible()
  await expect(log(page).getByText("Found it").last()).toBeVisible()
})

test("what it works with is changed for the next turn", async ({ page }) => {
  await open(page, "Codex", "~/code/plants", "settings")
  await expect(log(page).getByText(/, asks$/)).toBeVisible()
  await page.getByRole("button", { name: "What it works with" }).click()
  const panel = page.getByRole("dialog")
  await panel.getByRole("button", { name: /^fake.small$/i }).click()
  await panel.getByRole("button", { name: "high" }).click()
  await panel.getByText("Works without asking", { exact: true }).click()
  await page.keyboard.press("Escape")
  await expect(
    page.getByRole("button", { name: /fake.small · high · Works without asking/i }),
  ).toBeVisible()
  await say(page, "settings")
  await expect(log(page).getByText("model fake-small, effort high, free")).toBeVisible()
})

test("why it cannot go on is said, with what to do", async ({ page }) => {
  await open(page, "Claude Code", "~/code/plants", "fail limit")
  await expect(log(page).getByText(/used up/)).toBeVisible()
  await say(page, "die")
  await expect(
    log(page)
      .getByText(/^Claude Code quit in the middle/)
      .first(),
  ).toBeVisible()
  removeCodingAgents(user)
  await say(page, "say Hello")
  await expect(page.getByText(/install\.sh/)).toBeVisible()
  await expect(side(page).getByText("Stuck")).toBeVisible()
  installCodingAgents(user)
  await say(page, "say Back")
  await expect(log(page).getByText("Back", { exact: true })).toBeVisible()
  await expect(side(page).getByText("Stuck")).toHaveCount(0)
})

test("nothing is wider than a phone", async ({ browser, baseURL }) => {
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const page = await phone.newPage()
  const long = "x".repeat(300)
  await open(page, "Codex", "~/code/plants", `run echo ${long}`, `ask echo ${long}`, "say Done.")
  await expect(button(page, "Approve")).toBeVisible()
  await turns(page).tap()
  await step(page, /^Ran echo/).tap()
  const wide = await page.evaluate(
    () =>
      [...document.querySelectorAll("html, main")].filter((e) => e.scrollWidth > e.clientWidth)
        .length,
  )
  expect(wide).toBe(0)
  await button(page, "Approve").tap()
  await expect(log(page).getByText("Done.", { exact: true })).toBeVisible()
  await phone.close()
})

test("an agent that gets the Space alone ends the work there", async ({ page }) => {
  await open(page, "Codex", "~/code/plants", "sleep 600")
  await expect(button(page, "Stop")).toBeVisible()
  const room = page.url()
  await page.goto("/admin/spaces")
  await page.getByRole("main").getByRole("link", { name: "Workshop" }).click()
  await button(page, "Give to an agent").click()
  await button(page, "Ferney").click()
  await button(page, "Give to Ferney").click()
  await expect(page.getByText("Ferney has it alone.")).toBeVisible()
  await page.goto(room)
  await expect(page.getByRole("link", { name: "Open the Space" })).toBeVisible()
  await page.goto("/rooms/new")
  await button(page, "Codex").click()
  await expect(page.getByText("no agent may have it alone")).toBeVisible()

  // Without the Space, what was said there can still be read.
  await page.goto("/admin/spaces")
  await page.getByRole("main").getByRole("link", { name: "Workshop" }).click()
  await button(page, "Delete this Space").click()
  await button(page, "Delete Workshop").click()
  await expect(page).toHaveURL("/admin/spaces")
  await page.goto(room)
  await expect(page.getByRole("link", { name: "Open a new room" })).toBeVisible()
  await expect(box(page)).toHaveCount(0)
})
