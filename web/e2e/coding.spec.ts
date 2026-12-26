import { execFileSync } from "node:child_process"
import { randomBytes } from "node:crypto"

import { devices, expect, type Page, test } from "@playwright/test"

import { ofMachine } from "./admin"
import * as aside from "./aside"
import { installCodingAgents, removeCodingAgents, setCodingAgents } from "./coding"
import { give, visit } from "./front"
import { connected, type Step } from "./openrouter"
import { session } from "./session"
import { countNotes, notes } from "./sound"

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
  log(page).getByRole("button", { name: /^(Codex|Claude Code|Antigravity|Pi).*steps?/ })
const step = (page: Page, name: string | RegExp) => log(page).getByRole("button", { name })
const directory = (page: Page) => page.getByRole("combobox", { name: "Directory" })
// What stands at the foot of the box one opens a room with, each with a menu.
const place = (page: Page) => page.getByRole("button", { name: /^Where it works/ })
const model = (page: Page) => page.getByRole("button", { name: /^Model/ })
const asking = (page: Page) => page.getByRole("button", { name: /^Whether it asks first/ })
const option = (page: Page, name: string | RegExp) => page.getByRole("option", { name })

/** Closes the menu of the directory, and what it offers while one types. */
const leave = (page: Page) =>
  expect(async () => {
    await page.keyboard.press("Escape")
    await expect(directory(page)).toBeHidden({ timeout: 500 })
  }).toPass()

async function work(page: Page, where: string) {
  await place(page).click()
  await directory(page).fill(where)
  await leave(page)
}

async function say(page: Page, ...lines: string[]) {
  await box(page).fill(lines.join("\n"))
  await box(page).press("Enter")
}

async function open(page: Page, who: string, where: string, ...lines: string[]) {
  await page.goto("/rooms/new")
  await button(page, who).click()
  await work(page, where)
  await say(page, ...lines)
  await expect(page).toHaveURL(/\/rooms\/[0-9a-f-]{36}$/)
}

test("the only one there is is chosen from the start", async ({ page }) => {
  const provider = await connected(page)
  await visit(page, "Voltaire")
  const own = page.url()
  await button(page, "Pause").click()
  await button(page, "Pause").click()
  await expect(button(page, "Resume")).toBeVisible()

  await page.goto("/rooms/new")
  const chosen = page.getByRole("button", { name: "Ferney", exact: true, pressed: true })
  await expect(chosen).toBeVisible()
  await expect(page.getByRole("heading", { name: "Ferney", exact: true })).toBeVisible()
  await chosen.click()
  await expect(chosen).toHaveCount(0)
  await expect(page.getByRole("heading", { name: "Who do you want to talk to?" })).toBeVisible()
  await page.reload()
  await expect(chosen).toBeVisible()

  provider.willAs("birds/swift-2", { calls: [["say", { text: "Here again.", to: null }]] })
  await page.goto(own)
  await button(page, "Resume").click()
  await expect(button(page, "Pause")).toBeVisible()
  await page.goto("/")
  await side(page).getByRole("link", { name: "Voltaire" }).click()
  await expect(log(page).getByText("Here again.")).toBeVisible()
  provider.close()
})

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
  await ofMachine(page).click()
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
  const line = page.getByRole("main").getByRole("status").first()
  await button(page, "Codex").click()
  await expect(line).toContainText("Codex is not installed on Workshop.")
  // It takes one sentence, and the steps are there when one wants them.
  await expect(page.getByText(/install\.sh/)).toHaveCount(0)
  await button(page, "See the steps").click()
  await expect(page.getByText(/install\.sh/)).toBeVisible()
  setCodingAgents(user, { codex: { signed_out: true }, pi: { signed_out: true } })
  installCodingAgents(user)
  await button(page, "Look again").click()
  await expect(page.getByText("codex login --device-auth")).toBeVisible()
  await page.keyboard.press("Escape")
  await say(page, "say Hello")
  await expect(page.getByRole("alert")).toBeVisible()
  await expect(box(page)).toHaveValue("say Hello")
  // Pi has no account of its own: it lacks a model, and how it gets one is a
  // command within it.
  await button(page, "Pi").click()
  await expect(line).toContainText("Pi has no model it can use on Workshop yet.")
  await expect(model(page)).toHaveCount(0)
  await button(page, "See the steps").click()
  await expect(page.locator("code", { hasText: /^pi$/ })).toBeVisible()
  await expect(page.locator("code", { hasText: /^\/login$/ })).toBeVisible()
  setCodingAgents(user, { claude: { not_free: true } })
  await button(page, "Look again").click()
  await expect(directory(page)).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(model(page)).toContainText("Fake-large")
  await button(page, "Codex").click()

  // Whoever is pressed takes the place of the one before, in either row.
  const pressed = page.getByRole("button", { pressed: true })
  const heading = (name: string) => page.getByRole("heading", { name, exact: true })
  const alone = async (name: string, asks: string) => {
    await expect(heading(name)).toBeVisible()
    await expect(pressed).toHaveCount(1)
    await expect(pressed).toHaveAccessibleName(name)
    await expect(box(page)).toHaveAttribute("placeholder", asks)
  }
  await expect(line).toHaveText("Choose a directory to work in.")
  await alone("Codex", "What should Codex do?")
  await button(page, "Ferney").click()
  await alone("Ferney", "What do you want to talk about with Ferney?")
  await expect(line).toHaveText("This opens a room of its own, for one matter.")
  await expect(place(page)).toHaveCount(0)
  await button(page, "Pi").click()
  await alone("Pi", "What should Pi do?")
  await expect(place(page)).toBeVisible()
  // The same with the keyboard, which stays where it is.
  await button(page, "Voltaire").press("Enter")
  await alone("Voltaire", "What do you want to talk about with Voltaire?")
  await button(page, "Claude Code").press("Space")
  await alone("Claude Code", "What should Claude Code do?")
  await expect(button(page, "Claude Code")).toBeFocused()
  await button(page, "Claude Code").press("Enter")
  await expect(heading("Who do you want to talk to?")).toBeVisible()
  await expect(pressed).toHaveCount(0)
  await expect(place(page)).toHaveCount(0)
  await button(page, "Claude Code").press("Enter")
  await asking(page).click()
  await expect(page.getByText("Not possible on that machine")).toBeVisible()
  await expect(page.getByRole("radio", { name: "Works without asking" })).toBeDisabled()
  await expect(page.getByRole("radio", { name: "Asks first" })).toBeChecked()
})

test("a directory is found while one types, and one that is not there opens nothing", async ({
  page,
}) => {
  await page.goto("/rooms/new")
  await button(page, "Codex").click()
  await place(page).click()
  await directory(page).pressSequentially("~/code/")
  await expect(page.getByRole("option")).toHaveText(["letters", "plants"])
  await directory(page).pressSequentially("pl")
  await expect(page.getByRole("option")).toHaveText(["plants"])
  await directory(page).fill("~/code/nowhere")
  await leave(page)
  await say(page, "say Hello")
  // At the field, and in the line that says what will happen.
  await expect(page.getByText("There is no such directory")).toHaveCount(2)
  await expect(page).toHaveURL("/rooms/new")

  await directory(page).fill("~/code/letters")
  await expect(page.getByText("A git repository")).toBeVisible()
  await leave(page)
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

test("the next room begins where the last one did", async ({ page, context }) => {
  await countNotes(context)
  await page.goto("/settings")
  const sound = page.getByRole("group", { name: "Sound for coding agents" })
  await sound.getByRole("button", { name: "On" }).click()
  await open(page, "Codex", "~/code/letters", "say Hello")
  await expect(log(page).getByRole("article", { name: "Message from Codex" })).toBeVisible()
  // It is done, and that is heard though one looks on.
  await expect.poll(() => notes(page)).toBe(3)
  await page.goto("/rooms/new")
  await button(page, "Codex").click()
  await expect(place(page)).toHaveText(/letters.*Workshop$/)
  await place(page).click()
  await expect(directory(page)).toHaveValue("~/code/letters")

  // One opened from a directory in the side begins there, whatever was last.
  await page.evaluate(() => localStorage.removeItem("letterati.coding"))
  await page.goto("/settings")
  await side(page).getByRole("link", { name: "Open a room in letters · Workshop" }).click()
  await expect(place(page)).toHaveText(/letters.*Workshop$/)
  await place(page).click()
  await expect(directory(page)).toHaveValue(/^\/.*\/code\/letters$/)
})

for (const who of ["Codex", "Claude Code", "Antigravity", "Pi"])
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
    await expect(side(page).getByText("Waiting")).toBeVisible()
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
    await expect(side(page).getByText("Waiting")).toHaveCount(0)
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
  // The box is for words, and names none of it.
  await expect(model(page)).toHaveCount(0)
  await expect(asking(page)).toHaveCount(0)
  const details = await aside.open(page, "Details")
  const small = details.getByRole("radio", { name: /^fake.small/i })
  const large = details.getByRole("radio", { name: /^fake.large/i })
  const high = details.getByRole("button", { name: "high", exact: true })
  const free = details.getByRole("radio", { name: "Works without asking" })
  await expect(large).toBeChecked()
  await small.click()
  await expect(small).toBeChecked()
  await high.click()
  await expect(high).toHaveAttribute("aria-pressed", "true")
  // The same with the keyboard, and it says whose permissions it then has.
  await expect(free).toHaveAccessibleDescription(new RegExp(user))
  await details.getByRole("radio", { name: "Asks first" }).focus()
  await page.keyboard.press("ArrowDown")
  await expect(free).toBeChecked()
  await say(page, "settings")
  await expect(log(page).getByText("model fake-small, effort high, free")).toBeVisible()

  // What cannot be changed goes back to what it was, and it is said why.
  const change = /CodingAgentService\/ChangeCodingAgent$/
  await page.route(change, (route) =>
    route.fulfill({ status: 400, json: { code: "invalid_argument", message: "no such model" } }),
  )
  await large.click()
  await expect(details.getByRole("alert")).toContainText("Codex doesn’t accept this setting there.")
  await expect(small).toBeChecked()
  await expect(high).toHaveAttribute("aria-pressed", "true")
  await page.unroute(change)
  await large.click()
  await expect(large).toBeChecked()
  await expect(details.getByRole("alert")).toHaveCount(0)
})

test("the machine is asked for its models only by whoever looks at them", async ({ page }) => {
  await open(page, "Pi", "~/code/plants", "say Hello")
  await expect(log(page).getByText("Hello", { exact: true })).toBeVisible()
  let asked = 0
  await page.route("**/*CodingAgentService/LookAround", (route) => {
    asked++
    return route.abort()
  })
  await page.reload()
  await expect(log(page).getByText("Hello", { exact: true })).toBeVisible()
  expect(asked).toBe(0)
  const details = await aside.open(page, "Details")
  await expect.poll(() => asked).toBeGreaterThan(0)
  // What it works with is known all the same.
  await expect(details.getByRole("radio", { name: /Fake-large/ })).toBeChecked()
  await expect(details.getByRole("button", { name: "low", exact: true })).toHaveAttribute(
    "aria-pressed",
    "true",
  )
})

test("a model is found among hundreds, and is in front the next time", async ({ page }) => {
  await page.goto("/rooms/new")
  await button(page, "Pi").click()
  await model(page).click()
  // Those of a provider with so many are one line, below the few of the other.
  await expect(page.getByRole("option")).toHaveText([
    /^Fake-large/,
    /^Fake-small/,
    /^fake-router300$/,
  ])
  await option(page, "fake-router").click()
  await expect(page.getByRole("option")).toHaveCount(302)
  const search = page.getByRole("combobox", { name: "Search models" })
  await search.fill("no such")
  await expect(page.getByText("Nothing found for “no such”.")).toBeVisible()
  await search.fill("router 118")
  await expect(page.getByRole("option")).toHaveText([/^Maker 6: Model 118/])
  await search.press("Enter")
  await expect(model(page)).toContainText("Maker 6: Model 118")
  await page.keyboard.press("Escape")
  await work(page, "~/code/plants")
  await say(page, "settings")
  await expect(log(page).getByText(/^model fake-router\/maker-6\/model-118, /)).toBeVisible()

  await page.goto("/rooms/new")
  await button(page, "Pi").click()
  await model(page).click()
  await expect(page.getByRole("option").first()).toHaveText(/^Maker 6: Model 118fake-router/)
  await option(page, /^Fake-large/).click()
  await page.keyboard.press("Escape")
  await expect(model(page)).toContainText("Fake-large")
})

test("Pi says that Letterati asks for it, and how it gets a model again", async ({ page }) => {
  await open(page, "Pi", "~/code/plants", "ask echo watered")
  await expect(button(page, "Approve")).toBeVisible()
  const details = await aside.open(page, "Details")
  await expect(details.getByText(/^Pi never asks by itself, so Letterati asks/)).toBeVisible()
  await aside.shut(page)
  await button(page, "Approve").click()
  await turns(page).click()
  await expect(step(page, /^Ran echo watered/)).toBeVisible()

  setCodingAgents(user, { pi: { signed_out: true } })
  await say(page, "say Hello")
  await expect(page.getByText("Pi has no model it can use on Workshop yet.")).toBeVisible()
  await expect(page.locator("code", { hasText: /^\/login$/ })).toBeVisible()
  setCodingAgents(user, {})
  await say(page, "say Back")
  await expect(log(page).getByText("Back", { exact: true })).toBeVisible()
  // What there was to do about it is done.
  await expect(page.locator("code", { hasText: /^\/login$/ })).toHaveCount(0)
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

/** Ferney, whose model does as it is told. */
async function ferney(page: Page) {
  const provider = await connected(page)
  const will = (...steps: Step[]) => provider.willAs("birds/swift-1", ...steps)
  const says = (text: string, to: string[] | null = null) =>
    will({ calls: [["say", { text, to }]] })
  return { says, close: provider.close }
}
const said = (page: Page, by: string) =>
  log(page).getByRole("article", { name: `Message from ${by}` })
/** Whom the box says it writes to. */
const addressed = (page: Page, name: string) =>
  page.locator("form label").filter({ hasText: new RegExp(`^To ${name}$`) })
/** Has the words go to the other one of two from now on. */
const switcher = (page: Page, now: string, other: string) =>
  button(page, `To ${now}. Switch to ${other}`)
const topic = "See to the plants."

/** Has Codex come into the room that is open, to work with the plants. */
async function inviteCodex(page: Page) {
  const details = await aside.open(page)
  await aside.inviting(page)
  await details.getByRole("button", { name: "Codex", exact: true }).click()
  await work(page, "~/code/plants")
  await button(page, "Invite Codex").click()
  // From now on there is more to see beside the room.
  await expect(details.getByRole("tab")).toHaveText(["Edits", "Files", "Terminal", "Details"])
  await aside.shut(page)
}

test("an agent hands the work on, is told when it is done, and says so", async ({ page }) => {
  const { says, close } = await ferney(page)
  await page.goto("/rooms/new")
  await button(page, "Ferney").click()
  says("With what?")
  await say(page, topic)
  await expect(said(page, "Ferney").getByText("With what?")).toBeVisible()
  await inviteCodex(page)
  says(
    [
      "Water them, please.",
      "run until [ -e go ]; do sleep 0.1; done",
      "edit water.txt today",
      "say They are **watered**.",
    ].join("\n"),
    ["Codex"],
  )
  await say(page, "Ask Codex, please.")
  await expect(said(page, "Ferney").getByText("To Codex")).toBeVisible()
  await expect(page.locator("form").getByText("Running until")).toBeVisible()
  await expect(side(page).getByRole("link", { name: topic }).getByText("Working")).toBeAttached()
  await expect(button(page, "Stop")).toHaveCount(1)
  await expect(page.getByText("Ferney is writing")).toBeHidden()
  await expect(addressed(page, "Ferney")).toBeVisible()
  await expect(box(page)).toHaveAttribute("placeholder", "Say something to Ferney…")

  says("All of them have water.")
  run("touch code/plants/go")
  await expect(log(page).locator("strong", { hasText: "watered" })).toBeVisible()
  await expect(turns(page)).toContainText("To Ferney")
  await expect(said(page, "Ferney").getByText("All of them have water.")).toBeVisible()
  await expect(button(page, "Stop")).toHaveCount(0)
  expect(run("cd code/plants && cat water.txt && rm go water.txt")).toBe("today\n")
  close()
})

test("the coding agent is named directly, on a phone too", async ({ page, browser, baseURL }) => {
  const { close } = await ferney(page)
  await side(page).getByRole("link", { name: topic }).click()
  await expect(addressed(page, "Ferney")).toBeVisible()
  await box(page).fill("@codex\nsay Here I am.")
  await expect(addressed(page, "Codex")).toBeAttached()
  await expect(button(page, "To Ferney. Switch to Codex")).toHaveCount(0)
  await box(page).press("Enter")
  const mine = log(page).getByRole("article", { name: "Your message" }).last()
  await expect(mine).toContainText("@codex")
  await expect(mine.getByText(/^To /)).toHaveCount(0)
  await expect(log(page).getByText("Here I am.", { exact: true })).toBeVisible()
  await expect(addressed(page, "Ferney")).toBeVisible()
  // It answered the user, and nobody else has to do anything about it.
  await expect(turns(page).filter({ hasText: "To Ferney" })).toHaveCount(1)
  await expect(page.getByText("Ferney is writing")).toHaveCount(0)

  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const small = await phone.newPage()
  await small.goto(page.url())
  await button(small, "Say it to somebody").tap()
  await expect(small.getByRole("option")).toHaveText([/Ferney/, /Codex/, /everyone/])
  await small.getByRole("option", { name: "Codex" }).tap()
  await expect(addressed(small, "Codex")).toBeVisible()
  await expect(button(small, "To Ferney. Switch to Codex")).toHaveCount(0)
  await box(small).fill("")
  await expect(switcher(small, "Ferney", "Codex")).toBeVisible()
  expect(await wider(small)).toBe(0)
  await phone.close()

  // What it says with its tool while it works stands there with its name.
  await say(page, "@codex", 'call room_say {"text":"Halfway.","to":[]}', "say The rest too.")
  await expect(said(page, "Codex").getByText("Halfway.")).toBeVisible()
  await expect(log(page).getByText("The rest too.", { exact: true })).toBeVisible()
  // Its line comes only after what it said.
  await expect(turns(page)).toHaveCount(2)
  await turns(page).last().click()
  await expect(step(page, "Said something here")).toBeVisible()

  // Spoken to from now on, it needs no name, and a nudge has it look at what was
  // said to Ferney.
  await switcher(page, "Ferney", "Codex").click()
  await expect(addressed(page, "Codex")).toBeVisible()
  await say(page, "say Without a name.")
  await expect(log(page).getByText("Without a name.", { exact: true })).toBeVisible()
  await page.keyboard.press("Alt+/")
  await expect(addressed(page, "Ferney")).toBeVisible()
  await box(page).fill("Ferney alone hears this.")
  await box(page).press("Enter")
  await expect(log(page).getByText("Ferney alone hears this.")).toBeVisible()
  await log(page).getByRole("button", { name: "Nudge Codex" }).last().dblclick()
  await expect(log(page).getByText("You nudged Codex")).toBeVisible()
  // With nothing that it is to do, the program repeats what it was told.
  await expect(
    log(page).getByText(/^heard: .*Ferney alone hears this\..*The user nudged you now/),
  ).toBeVisible()
  await expect(addressed(page, "Ferney")).toBeVisible()

  // There is one way to stop, for both of them.
  await say(page, "@codex", "run sleep 600")
  await expect(page.locator("form").getByText("Running sleep 600")).toBeVisible()
  await button(page, "Stop").click()
  await expect(turns(page).last()).toContainText("Stopped")
  await expect(log(page).getByText("You stopped the room")).toBeVisible()
  await expect(button(page, "Stop")).toHaveCount(0)
  close()
})

test("an agent is invited to a coding agent, and taken out again", async ({ page }) => {
  const { close } = await ferney(page)
  await open(page, "Claude Code", "~/code/plants", "say Alone so far.")
  await expect(log(page).getByText("Alone so far.", { exact: true })).toBeVisible()
  const details = await aside.open(page, "Details")
  await aside.inviting(page)
  await button(page, "Invite Ferney").click()
  await expect(button(page, "Remove Ferney")).toBeVisible()
  await expect(
    details.getByText("with Claude Code here there is room for one agent only"),
  ).toBeVisible()
  await expect(button(page, "Invite Voltaire")).toHaveCount(0)
  await expect(log(page).getByText("You brought Ferney in")).toBeVisible()
  // Whoever was there first still hears what names nobody.
  await expect(addressed(page, "Claude Code")).toBeVisible()
  await say(page, "say Still me.")
  await expect(log(page).getByText("Still me.", { exact: true })).toBeVisible()

  await button(page, "Remove Ferney").click()
  await button(page, "Remove Ferney").click()
  await aside.inviting(page)
  await expect(button(page, "Invite Voltaire")).toBeVisible()
  await expect(log(page).getByText("You took Ferney out")).toBeVisible()
  await say(page, "say Alone again.")
  await expect(log(page).getByText("Alone again.", { exact: true })).toBeVisible()
  close()
})

test("a coding agent comes into a room that is open, and knows what was said", async ({ page }) => {
  const { says, close } = await ferney(page)
  await page.goto("/rooms/new")
  await button(page, "Ferney").click()
  says("Shade, and little water.")
  await say(page, "What do the ferns need?")
  await expect(said(page, "Ferney").getByText("Shade, and little water.")).toBeVisible()
  await box(page).fill("And the")

  const details = await aside.open(page)
  await aside.inviting(page)
  const codex = details.getByRole("button", { name: "Codex", exact: true })
  await codex.click()
  await expect(codex).toHaveAttribute("aria-expanded", "true")
  await expect(model(page)).toContainText("Fake-large")
  await expect(asking(page)).toContainText("Asks first")
  await work(page, "~/code/nowhere")
  await button(page, "Invite Codex").click()
  await expect(details.getByText("There is no such directory.").first()).toBeVisible()
  await directory(page).fill("~/code/plants")
  await leave(page)
  await expect(details.getByText("It works in ~/code/plants on Workshop.")).toBeVisible()
  await button(page, "Invite Codex").click()

  // The page has all of it at once, and nothing that was typed is lost.
  await expect(log(page).getByText("You brought Codex in")).toBeVisible()
  await expect(details.getByRole("tab")).toHaveText(["Edits", "Files", "Terminal", "Details"])
  await expect(box(page)).toHaveValue("And the")
  await expect(box(page)).toBeFocused()
  await page.keyboard.type(" lilies?")
  await expect(box(page)).toHaveValue("And the lilies?")
  // It does nothing by itself, and who names nobody still speaks to Ferney.
  await expect(turns(page)).toHaveCount(0)
  await expect(addressed(page, "Ferney")).toBeVisible()

  await box(page).fill("")
  await box(page).pressSequentially("@codex what was said of them?")
  await box(page).press("Enter")
  await expect(said(page, "Codex")).toContainText(/heard: .*Shade, and little water\./)
  await expect(said(page, "Codex")).toContainText("what was said of them?")

  await aside.open(page, "Details")
  await expect(details.getByRole("link", { name: "Workshop" })).toBeVisible()
  await expect(
    aside.panel(page).getByText(/^\/home\/.*\/code\/plants$|^~\/code\/plants$/),
  ).toBeVisible()
  await expect(details.getByText("Nobody else can come")).toBeVisible()
  await expect(details.getByRole("button", { name: "Invite", exact: true })).toHaveCount(0)
  close()
})

test("a coding agent comes with the @ that names it, and is taken out again", async ({ page }) => {
  const { says, close } = await ferney(page)
  await page.goto("/rooms/new")
  await button(page, "Ferney").click()
  says("Mulch them.")
  await say(page, "How do I keep the beds damp?")
  await expect(said(page, "Ferney").getByText("Mulch them.")).toBeVisible()

  await box(page).pressSequentially("@cod")
  await option(page, /^Codex/).click()
  await expect(page.getByText("Codex will join")).toBeVisible()
  await work(page, "~/code/plants")
  await expect(page.getByText("can’t be changed afterwards")).toBeVisible()
  await say(page, "@Codex", "say Mulch it is.", "run sleep 600")
  await expect(log(page).getByText("You brought Codex in")).toBeVisible()
  await expect(page.locator("form").getByText("Running sleep 600")).toBeVisible()
  // With one of each nobody else can come.
  await box(page).fill("@")
  await expect(page.getByRole("option")).toHaveText([/Ferney/, /Codex/, /everyone/])
  await box(page).fill("")

  const details = await aside.open(page, "Terminal")
  await button(page, "New terminal").click()
  const terminal = details.getByRole("button", { name: /^End / })
  await expect(terminal).toBeVisible()
  await aside.open(page, "Details")
  await button(page, "Remove Codex").click()
  await expect(details.getByText("What it said and did stays here.")).toBeVisible()
  await button(page, "Remove Codex").click()
  await expect(log(page).getByText("You took Codex out")).toBeVisible()
  await expect(turns(page).last()).toContainText("Stopped")
  await expect(button(page, "Stop")).toHaveCount(0)
  await turns(page).last().click()
  await expect(step(page, /sleep 600/)).toBeVisible()
  expect(root(`pgrep -u ${user} -x sleep || true`)).toBe("")
  // The user's own terminal goes on.
  await expect(details.getByRole("tab")).toHaveText(["Files", "Terminal", "Details"])
  await aside.open(page, "Terminal")
  await expect(terminal).toBeVisible()
  await aside.open(page, "Details")

  // The next one works where the room does, which is not asked again.
  await expect(
    details.getByRole("tabpanel", { name: "Details" }).getByText(/code\/plants$/),
  ).toBeVisible()
  await box(page).fill("@Claude Code\nsay Here now.")
  await expect(page.getByText("Claude Code will join")).toBeVisible()
  await expect(place(page)).toHaveCount(0)
  await box(page).press("Enter")
  await expect(log(page).getByText("You brought Claude Code in")).toBeVisible()
  // It has what was said before, and the program does what it is told there too.
  await expect(page.locator("form").getByText("Running sleep 600")).toBeVisible()
  await button(page, "Stop").click()
  await expect(button(page, "Stop")).toHaveCount(0)
  close()
})

test("where two agents are, it is said why no coding agent can come", async ({ page }) => {
  const { says, close } = await ferney(page)
  await page.goto("/rooms/new")
  await button(page, "Ferney").click()
  says("I do.")
  await say(page, "Do you like ferns?")
  await expect(said(page, "Ferney").getByText("I do.")).toBeVisible()
  const details = await aside.open(page)
  await aside.inviting(page)
  await button(page, "Invite Voltaire").click()
  await expect(details.getByText("because there is more than one agent")).toBeVisible()
  await expect(details.getByRole("button", { name: "Codex", exact: true })).toHaveCount(0)
  await button(page, "Remove Voltaire").click()
  await button(page, "Remove Voltaire").click()
  await aside.inviting(page)
  await expect(details.getByRole("button", { name: "Codex", exact: true })).toBeVisible()
  close()
})

/** How many things there are that one would have to push aside. */
const wider = (page: Page) =>
  page.evaluate(
    () =>
      [...document.querySelectorAll("html, main")].filter((e) => e.scrollWidth > e.clientWidth)
        .length,
  )

/** A repository on a branch of its own with something of everything in it, and a
 * second worktree. */
const garden = `
set -e
mkdir -p ~/code/garden/beds ~/code/garden/pictures
cd ~/code/garden
git init -q -b main
git config user.name Wren
git config user.email wren@example.org
seq -f 'rose %g' 40 > beds/roses.txt
echo old > beds/old.txt
echo build/ > .gitignore
echo '${"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="}' | base64 -d > pictures/leaf.png
cat > page.html <<'END'
<h1>Before</h1><script>
let kept = "", above = ""
try { kept = localStorage.length } catch { kept = "shut in" }
try { above = parent.document.title } catch { above = "shut out" }
document.querySelector("h1").textContent = kept + ", " + above
</script>
END
git add .
git commit -qm "Lay out the beds"
git worktree add -q -b shade ../shade
cd ../shade
echo moss > beds/moss.txt
git add .
git commit -qm "Plant moss"
cd ../garden
git switch -qc spring
sed -i 's/^rose 20$/peony 20/' beds/roses.txt
git rm -q beds/old.txt
git commit -qam "Plant a peony"
mkdir -p build
echo made > build/made.txt
ln -s /etc/hostname outside
`

test("what a coding agent changed is seen beside the room", async ({ page }) => {
  execFileSync("docker", ["exec", "-i", "letterati-test-ssh", "su", "-", user, "-c", "bash"], {
    input: garden,
  })
  await open(
    page,
    "Codex",
    "~/code/garden",
    "edit beds/ferns.txt In the shade",
    "edit ../notes.txt Water them",
    "say Planted.",
  )
  await expect(log(page).getByText("Planted.", { exact: true })).toBeVisible()
  const pane = aside.pane(page)
  await expect(pane).toHaveCount(0)
  await log(page)
    .getByRole("button", { name: /^2 files/ })
    .click()
  await expect(pane.getByRole("tab", { name: "Changes" })).toHaveAttribute("aria-selected", "true")
  // The steps of the turn stay as they were.
  await expect(turns(page)).toHaveAttribute("aria-expanded", "false")

  // What was committed since the branch began, what was not, and what is new.
  const file = (name: string | RegExp) => pane.getByRole("heading").getByRole("button", { name })
  const beds = pane.getByRole("region", { name: "beds" })
  await expect(aside.panel(page).getByText(/^Against main/)).toBeVisible()
  await expect(beds.getByRole("button")).toHaveText([/^ferns.txt/, /^old.txt/, /^roses.txt/])
  await expect(file(/^ferns.txt.*new/)).toBeVisible()
  await expect(file(/^old.txt.*deleted/)).toBeVisible()
  await expect(aside.panel(page).getByText("moss.txt")).toHaveCount(0)
  // What it edited elsewhere stands apart.
  await expect(
    pane.getByRole("region", { name: "Other files Codex edited" }).getByRole("button"),
  ).toHaveText([/notes.txt/])

  await file(/^roses.txt/).click()
  await expect(aside.panel(page).getByText("peony 20")).toBeVisible()
  await expect(aside.panel(page).getByText("rose 20", { exact: true })).toBeVisible()
  await expect(aside.panel(page).getByText("rose 40", { exact: true })).toHaveCount(0)
  await pane.getByRole("button", { name: "Whole file" }).click()
  await expect(aside.panel(page).getByText("rose 40", { exact: true })).toBeAttached()
  await expect(aside.panel(page).getByText("rose 20", { exact: true })).toHaveCount(0)
  await pane.getByRole("button", { name: "Diff", exact: true }).click()
  await expect(aside.panel(page).getByText("rose 40", { exact: true })).toHaveCount(0)

  // After a turn it is read again, and what is open stays so.
  await say(page, "run sed -i s/peony/lily/ beds/roses.txt && echo new > top.txt")
  await expect(aside.panel(page).getByText("lily 20")).toBeVisible()
  await expect(pane.getByRole("region", { name: "Top directory" })).toContainText("top.txt")
  await file(/^roses.txt/).click()
  await expect(aside.panel(page).getByText("lily 20")).toHaveCount(0)
  // Without one, once somebody asks.
  run("rm code/garden/top.txt")
  await pane.getByRole("button", { name: "Read again" }).click()
  await expect(aside.panel(page).getByText("top.txt")).toHaveCount(0)

  // From a file one gets to where it was made.
  const made = step(page, /^Created ferns.txt/)
  await expect(made).toHaveCount(0)
  await file(/^ferns.txt/).click()
  await pane.getByRole("button", { name: "Go to the step" }).click()
  await expect(made).toBeInViewport()
  await expect(made).toHaveAttribute("aria-expanded", "true")

  // Another worktree of the repository has changes of its own.
  await pane.getByRole("button", { name: "Worktree spring" }).click()
  await page.getByRole("menuitemradio", { name: /^shade/ }).click()
  await expect(file(/^moss.txt/)).toBeVisible()
  await expect(file(/^roses.txt/)).toHaveCount(0)
  await pane.getByRole("tab", { name: "Files" }).click()
  await expect(pane.getByRole("button", { name: "Worktree shade" })).toBeVisible()
})

test("the files where it works are read, and a page there runs shut in", async ({ page }) => {
  await open(page, "Codex", "~/code/garden", "say Look around.")
  await expect(log(page).getByText("Look around.", { exact: true })).toBeVisible()
  const pane = await aside.open(page, "Files")
  const entry = (name: RegExp) => pane.getByRole("button", { name })
  await expect(entry(/^beds.*Has changes/)).toBeVisible()
  await expect(entry(/^build/)).toHaveCount(0)
  await pane.getByRole("button", { name: "Show files git ignores" }).click()
  await entry(/^build/).click()
  await expect(entry(/^made.txt/)).toBeVisible()
  // Where a link leads is said, and it is not gone after.
  await expect(aside.panel(page).getByText("/etc/hostname")).toBeVisible()
  await expect(entry(/^outside/)).toHaveCount(0)

  await entry(/^beds/).focus()
  await page.keyboard.press("Enter")
  await entry(/^roses.txt.*Changed/).click()
  await expect(aside.panel(page).getByText("rose 40", { exact: true })).toBeAttached()
  await expect(
    aside
      .panel(page)
      .getByText(/^Read at/)
      .last(),
  ).toBeVisible()
  await pane.getByRole("button", { name: "Back to the files" }).click()
  await expect(entry(/^roses.txt/)).toBeFocused()

  await entry(/^pictures/).click()
  await entry(/^leaf.png/).click()
  await pane.getByRole("button", { name: /leaf.png/ }).click()
  await expect(page.getByRole("dialog").getByRole("img", { name: "leaf.png" })).toBeVisible()
  await page.keyboard.press("Escape")
  await pane.getByRole("button", { name: "Back to the files" }).click()

  await entry(/^page.html/).click()
  await expect(aside.panel(page).getByText("<h1>Before</h1>")).toBeVisible()
  // Its colours come from a worker, which the core's policy could keep from its languages.
  await expect(aside.panel(page).locator(".text-code-keyword", { hasText: "h1" })).toHaveCount(2)
  const frame = pane.locator("iframe")
  await expect(frame).toHaveCount(0)
  await pane.getByRole("button", { name: "Run", exact: true }).click()
  await expect(
    frame.contentFrame().getByRole("heading", { name: "shut in, shut out" }),
  ).toBeVisible()
  await pane.getByRole("button", { name: "Source", exact: true }).click()
  await expect(frame).toHaveCount(0)

  // One that is gone meanwhile says so.
  run("mv code/garden/page.html code/garden/other.html")
  await pane.getByRole("button", { name: "Read again" }).last().click()
  await expect(aside.panel(page).getByText("This file is no longer there.")).toBeVisible()
  run("mv code/garden/other.html code/garden/page.html")
})

test("a line of a file is quoted into the message", async ({ page, browser, baseURL }) => {
  await open(page, "Codex", "~/code/garden", "say Ask away.")
  await expect(log(page).getByText("Ask away.", { exact: true })).toBeVisible()
  await box(page).fill("What about")
  const pane = await aside.open(page, "Changes")
  await pane.getByRole("button", { name: /^roses.txt/ }).click()
  const quoted = page.locator("form").getByRole("blockquote")
  await pane.getByRole("button", { name: "Quote removed line 20" }).click()
  await expect(quoted).toContainText("rose 20")
  // Another one takes its place, and what was written stays.
  await pane.getByRole("button", { name: "Quote line 20", exact: true }).click()
  await expect(quoted).toHaveCount(1)
  await expect(quoted).toHaveAccessibleName("beds/roses.txt, line 20")
  await expect(quoted).toContainText("lily 20")
  await expect(box(page)).toHaveValue("What about")
  await expect(box(page)).toBeFocused()
  await button(page, "Remove the quoted line").click()
  await expect(quoted).toHaveCount(0)

  await pane.getByRole("button", { name: "Quote line 21", exact: true }).click()
  await page.reload()
  await expect(quoted).toContainText("rose 21")
  await box(page).press("End")
  await page.keyboard.type(" this one?")
  await box(page).press("Enter")
  await expect(quoted).toHaveCount(0)
  const mine = log(page).getByRole("article", { name: "Your message" }).last()
  await expect(mine.getByRole("blockquote")).toHaveAccessibleName("beds/roses.txt, line 21")
  await expect(mine).toContainText("What about this one?")
  // It has the line in front of it.
  const heard = log(page).getByRole("article", { name: "Message from Codex" }).last()
  await expect(heard).toContainText("beds/roses.txt:21: rose 21")
  await expect(heard).toContainText("What about this one?")

  // On a phone the pane covers the room, and gives way to what was quoted.
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const small = await phone.newPage()
  await small.goto(page.url())
  await button(small, "Side pane").tap()
  const over = aside.pane(small)
  await expect(over.getByRole("button", { name: "Back to the conversation" })).toBeFocused()
  await over.getByRole("button", { name: /^roses.txt/ }).tap()
  await over.getByRole("button", { name: "Quote line 20", exact: true }).scrollIntoViewIfNeeded()
  expect(await wider(small)).toBe(0)
  await over.getByRole("button", { name: "Quote line 20", exact: true }).tap()
  await expect(over).toBeHidden()
  await expect(small.locator("form").getByRole("blockquote")).toContainText("lily 20")
  await expect(small).toHaveURL(page.url())
  await phone.close()
})

test("where no repository is, its edits are kept, and the pane is as wide as one makes it", async ({
  page,
}) => {
  await open(page, "Codex", "~/code/plants", "edit seeds.txt basil", "edit seeds.txt basil, mint")
  await expect(turns(page)).toBeVisible()
  const pane = await aside.open(page)
  const tab = (name: string) => pane.getByRole("tab", { name })
  await expect(tab("Files")).toHaveAttribute("aria-selected", "true")
  await expect(pane.getByRole("tab")).toHaveText(["Edits", "Files", "Terminal", "Details"])
  await expect(pane.getByRole("button", { name: /^seeds.txt/ })).toBeVisible()
  await tab("Files").press("ArrowLeft")
  await page.keyboard.press("Enter")
  await expect(tab("Edits")).toHaveAttribute("aria-selected", "true")
  await pane.getByRole("button", { name: /^seeds.txt.*2 edits/ }).click()
  await expect(aside.panel(page).getByText("basil, mint").last()).toBeVisible()

  const edge = pane.getByRole("separator", { name: "Resize the side pane" })
  const width = async () => Math.round((await pane.boundingBox())!.width)
  const before = await width()
  await edge.focus()
  await page.keyboard.press("ArrowLeft")
  await expect.poll(width).toBe(before + 24)
  await page.keyboard.press("Home")
  await expect.poll(width).toBeLessThan(before)
  const least = await width()
  const { x, width: thick } = (await edge.boundingBox())!
  await page.mouse.move(x + thick / 2, 300)
  await page.mouse.down()
  await page.mouse.move(x + thick / 2 - 60, 300, { steps: 4 })
  await page.mouse.up()
  await expect.poll(width).toBe(least + 60)

  // This device remembers it, for every room.
  await page.goto("/")
  await side(page).getByRole("link", { name: "say Look around." }).click()
  await expect(pane).toBeVisible()
  await expect.poll(width).toBe(least + 60)
  await aside.shut(page)
  await page.reload()
  await expect(box(page)).toBeVisible()
  await expect(pane).toHaveCount(0)
  run("rm code/plants/seeds.txt")
})

test("an agent brings one into its own Space, where it asks nobody", async ({ page }) => {
  const provider = await connected(page)
  const will = (tool: string, args: object) =>
    provider.willAs("birds/swift-1", { calls: [[tool, args]] })
  await page.goto("/admin/spaces")
  await page.getByRole("main").getByRole("link", { name: "Workshop" }).click()
  await give(page, "Ferney", "Exclusive")
  await expect(page.getByRole("group", { name: "Workshop" })).toContainText("Exclusive")

  will("invite", { name: "Codex", space: null, directory: "~/code/plants" })
  will("say", { text: "ask touch asked\nsay It is **done**.", to: ["Codex"] })
  await page.goto("/rooms/new")
  await button(page, "Ferney").click()
  await say(page, "Have the ferns looked after.")
  await expect(log(page).getByText("Ferney brought Codex in")).toBeVisible()
  await expect(said(page, "Codex").locator("strong", { hasText: "done" })).toBeVisible()
  await expect(button(page, "Approve")).toHaveCount(0)
  expect(run("cd code/plants && ls asked && rm asked")).toBe("asked\n")
  // The model can be changed there, and that it asks nobody cannot.
  const room = page.url()
  const details = await aside.open(page, "Details")
  await expect(details.getByRole("radio", { name: "Asks first" })).toHaveCount(0)
  await details.getByRole("radio", { name: /Fake-small/ }).click()
  await expect(details.getByRole("radio", { name: /Fake-small/ })).toBeChecked()
  await expect(details.getByText("This is Ferney’s own Space.")).toBeVisible()
  await expect(details.getByText("Nothing Codex does there needs your approval.")).toBeVisible()

  // It works there only while Ferney is here, and has the Space.
  await button(page, "Remove Ferney").click()
  await button(page, "Remove Ferney").click()
  await aside.inviting(page)
  await expect(button(page, "Invite Ferney")).toBeVisible()
  await expect(page.getByText("that agent is not here")).toBeVisible()
  await say(page, "run true", "say Back at it.")
  await expect(turns(page)).toHaveCount(1)
  // What there is in it is not to be seen meanwhile.
  await aside.open(page, "Files")
  await expect(aside.panel(page).getByText("Codex can no longer work here")).toBeVisible()
  await aside.open(page, "Details")
  await button(page, "Invite Ferney").click()
  await expect(log(page).getByText("Back at it.", { exact: true })).toBeVisible()
  await expect(turns(page)).toHaveCount(2)
  await expect(page.getByText("that agent is not here")).toHaveCount(0)

  await visit(page, "Ferney")
  await button(page, "Take back").click()
  await button(page, "Take it back from Ferney").click()
  await expect(button(page, "Give it a Space")).toBeVisible()
  await page.goto(room)
  await expect(page.getByText("Workshop is no longer the agent’s own.")).toBeVisible()
  await expect(page.getByRole("link", { name: "Open the Space" })).toBeVisible()
  provider.close()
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
  expect(await wider(page)).toBe(0)
  await button(page, "Approve").tap()
  await expect(log(page).getByText("Done.", { exact: true })).toBeVisible()
  await phone.close()
})

test("a terminal beside the room is still there after the page is loaded anew", async ({
  page,
}) => {
  await open(page, "Codex", "~/code/plants", "say Hello")
  const pane = await aside.open(page, "Terminal")
  await button(page, "New terminal").click()
  const terminal = page.frameLocator("iframe").getByRole("main")
  await expect(terminal).toContainText("plants$")
  await page.keyboard.type("echo $((40 + 2)) >>grown; cat grown\n")
  await expect(terminal).toContainText(/^\s*42\s*$/m, { useInnerText: true })
  await page.reload()
  await expect(terminal).toContainText(/^\s*42\s*$/m, { useInnerText: true })
  expect(run("cat code/plants/grown && rm code/plants/grown")).toBe("42\n")

  await pane.getByRole("button", { name: "End “plants”" }).click()
  await button(page, "End terminal").click()
  await expect(button(page, "New terminal")).toBeVisible()
  await expect(page.locator("iframe")).toHaveCount(0)
})

test("an agent that gets the Space alone ends the work there", async ({ page }) => {
  await open(page, "Codex", "~/code/plants", "sleep 600")
  await expect(button(page, "Stop")).toBeVisible()
  const room = page.url()
  await page.goto("/admin/spaces")
  await page.getByRole("main").getByRole("link", { name: "Workshop" }).click()
  await give(page, "Ferney", "Exclusive")
  await expect(page.getByRole("group", { name: "Workshop" })).toContainText("Exclusive")
  await page.goto(room)
  await expect(page.getByRole("link", { name: "Open the Space" })).toBeVisible()
  await page.goto("/rooms/new")
  await button(page, "Codex").click()
  await expect(page.getByText("no agent may have it alone")).toBeVisible()
  await place(page).click()
  await expect(page.getByRole("link", { name: "Connect a machine" })).toBeVisible()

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
