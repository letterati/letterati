import { execFileSync } from "node:child_process"
import { randomBytes } from "node:crypto"

import { devices, expect, type Page, test } from "@playwright/test"

import { ofMachine } from "./admin"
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
// What stands at the foot of the box, each with a menu.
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
  await model(page).click()
  await option(page, /^fake.small/i).click()
  await page.getByRole("button", { name: "high", exact: true }).click()
  await page.keyboard.press("Escape")
  await expect(model(page)).toHaveText(/fake.small.*high/i)
  await asking(page).click()
  await page.getByRole("radio", { name: "Works without asking" }).click()
  await page.keyboard.press("Escape")
  await expect(asking(page)).toContainText("Works without asking")
  await say(page, "settings")
  await expect(log(page).getByText("model fake-small, effort high, free")).toBeVisible()
})

test("a room names its model without asking the machine", async ({ page }) => {
  await open(page, "Pi", "~/code/plants", "say Hello")
  await expect(log(page).getByText("Hello", { exact: true })).toBeVisible()
  let asked = 0
  await page.route("**/*CodingAgentService/LookAround", (route) => {
    asked++
    return route.abort()
  })
  await page.reload()
  await expect(model(page)).toHaveText(/Fake-large.*low/)
  expect(asked).toBe(0)
  // What there is besides is asked for once one wants to choose.
  await model(page).click()
  await expect.poll(() => asked).toBeGreaterThan(0)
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
  await asking(page).click()
  await expect(page.getByText(/^Pi never asks by itself, so Letterati asks/)).toBeVisible()
  await page.keyboard.press("Escape")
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

/** What a room is about and who is there, once it is open. */
async function about(page: Page) {
  await page.getByRole("button", { name: "Who is here" }).click()
  return page.getByRole("dialog", { name: "About this room" })
}

/** Has Codex come into the room that is open, to work with the plants. */
async function inviteCodex(page: Page) {
  const dialog = await about(page)
  await dialog.getByRole("button", { name: "Codex", exact: true }).click()
  await work(page, "~/code/plants")
  await button(page, "Invite Codex").click()
  await expect(dialog).toBeHidden()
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
  await expect(button(page, "Say it to somebody")).toHaveCount(0)
  await page.getByRole("button", { name: "Who is here" }).click()
  const dialog = page.getByRole("dialog", { name: "About this room" })
  await expect(dialog.getByRole("button", { name: "Remove" })).toHaveCount(0)
  await button(page, "Invite Ferney").click()
  await expect(button(page, "Remove Ferney")).toBeVisible()
  await expect(
    dialog.getByText("with Claude Code here there is room for one agent only"),
  ).toBeVisible()
  await expect(button(page, "Invite Voltaire")).toHaveCount(0)
  await button(page, "Close").click()
  await expect(log(page).getByText("You brought Ferney in")).toBeVisible()
  // Whoever was there first still hears what names nobody.
  await expect(addressed(page, "Claude Code")).toBeVisible()
  await say(page, "say Still me.")
  await expect(log(page).getByText("Still me.", { exact: true })).toBeVisible()

  await page.getByRole("button", { name: "Who is here" }).click()
  await button(page, "Remove Ferney").click()
  await button(page, "Remove Ferney").click()
  await expect(button(page, "Invite Voltaire")).toBeVisible()
  await button(page, "Close").click()
  await expect(log(page).getByText("You took Ferney out")).toBeVisible()
  await expect(button(page, "Say it to somebody")).toHaveCount(0)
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

  const dialog = await about(page)
  const codex = dialog.getByRole("button", { name: "Codex", exact: true })
  await codex.click()
  await expect(codex).toHaveAttribute("aria-expanded", "true")
  await expect(model(page)).toContainText("Fake-large")
  await expect(asking(page)).toContainText("Asks first")
  await work(page, "~/code/nowhere")
  await button(page, "Invite Codex").click()
  await expect(dialog.getByText("There is no such directory.").first()).toBeVisible()
  await directory(page).fill("~/code/plants")
  await leave(page)
  await expect(dialog.getByRole("status")).toHaveText("It works in ~/code/plants on Workshop.")
  await button(page, "Invite Codex").click()

  // The page has all of it at once, and nothing that was typed is lost.
  await expect(log(page).getByText("You brought Codex in")).toBeVisible()
  await expect(dialog).toBeHidden()
  await expect(page.getByText(/^Workshop · .*plants$/)).toBeVisible()
  await expect(model(page)).toContainText("Fake-large")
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

  await about(page)
  await expect(dialog.getByText("Nobody else can come")).toBeVisible()
  await expect(dialog.getByRole("button", { name: "Pi", exact: true })).toHaveCount(0)
  close()
})

test("where two agents are, it is said why no coding agent can come", async ({ page }) => {
  const { says, close } = await ferney(page)
  await page.goto("/rooms/new")
  await button(page, "Ferney").click()
  says("I do.")
  await say(page, "Do you like ferns?")
  await expect(said(page, "Ferney").getByText("I do.")).toBeVisible()
  const dialog = await about(page)
  await button(page, "Invite Voltaire").click()
  await expect(dialog.getByText("because there is more than one agent")).toBeVisible()
  await expect(dialog.getByRole("button", { name: "Codex", exact: true })).toHaveCount(0)
  await button(page, "Remove Voltaire").click()
  await button(page, "Remove Voltaire").click()
  await expect(dialog.getByRole("button", { name: "Codex", exact: true })).toBeVisible()
  close()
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
  await expect(asking(page)).toHaveCount(0)
  await model(page).click()
  await option(page, /Fake-small/).click()
  await page.keyboard.press("Escape")
  await expect(model(page)).toContainText("Fake-small")
  const room = page.url()
  const dialog = await about(page)
  await expect(dialog.getByText("This is Ferney’s own Space.")).toBeVisible()
  await expect(dialog.getByText("Nothing Codex does there needs your approval.")).toBeVisible()

  // It works there only while Ferney is here, and has the Space.
  await button(page, "Remove Ferney").click()
  await button(page, "Remove Ferney").click()
  await expect(button(page, "Invite Ferney")).toBeVisible()
  await button(page, "Close").click()
  await expect(page.getByText("that agent is not here")).toBeVisible()
  await say(page, "run true", "say Back at it.")
  await expect(turns(page)).toHaveCount(1)
  await about(page)
  await button(page, "Invite Ferney").click()
  await button(page, "Close").click()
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

/** How many things there are that one would have to push aside. */
const wider = (page: Page) =>
  page.evaluate(
    () =>
      [...document.querySelectorAll("html, main")].filter((e) => e.scrollWidth > e.clientWidth)
        .length,
  )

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
