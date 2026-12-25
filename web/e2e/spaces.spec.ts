import { execFileSync } from "node:child_process"
import { randomBytes } from "node:crypto"

import { devices, expect, type Page, test } from "@playwright/test"

import { ofMachine } from "./admin"
import { machine } from "./coding"
import { give, visit } from "./front"
import { connected } from "./openrouter"
import { session } from "./session"

// Ferney and Voltaire are there. The machine is the one `mise run test-ssh`
// starts, with a user of this test's own.
test.describe.configure({ mode: "serial" })

const { hostname: host, port } = new URL(process.env.LETTERATI_TEST_SSH_URL!)
const user = `ws${randomBytes(4).toString("hex")}`
/** As long as a name gets, and wide. */
const long = "WWWW MMMM ".repeat(4).trim()

const root = (script: string) =>
  execFileSync("docker", ["exec", machine, "sh", "-c", script], { encoding: "utf8" })
/** Runs what the page says is to be run there. */
const run = (command: string) =>
  execFileSync("docker", ["exec", machine, "su", "-", user, "-c", command], {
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
/** A Space on the page of an agent that has it. */
const held = (page: Page, name: string) => page.getByRole("group", { name, exact: true })
/** An agent on the page of a Space that it has. */
const holder = (page: Page, name: string) =>
  part(page, "Who has it").getByRole("link", { name: new RegExp(`^${name}`) })
/** The commands the page shows, each beside its button. */
const commands = (page: Page) =>
  page.locator("code").filter({ has: page.locator("xpath=../button") })

/** Whether a finger finds everything on the page, and nothing is wider than
 * the screen. */
const fits = async (page: Page) => {
  const small = await page
    .getByRole("main")
    .evaluate((main) =>
      [...main.querySelectorAll("a, button, input, textarea")]
        .filter((e) => e.getBoundingClientRect().height < 44)
        .map((e) => e.outerHTML),
    )
  expect(small).toEqual([])
  const wide = await page.evaluate(() =>
    [...document.querySelectorAll("html, main, main *")]
      .filter((e) => e.scrollWidth > e.clientWidth && getComputedStyle(e).overflowX !== "hidden")
      .filter((e) => getComputedStyle(e).display !== "inline")
      .map((e) => e.outerHTML.slice(0, 200)),
  )
  expect(wide).toEqual([])
}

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

test("it is one agent's alone, or some share it", async ({ page }) => {
  const space = async () => {
    await page.goto("/admin/spaces")
    await page.getByRole("main").getByRole("link", { name: host }).click()
    await expect(part(page, "Who has it")).toBeVisible()
  }
  const to = (name: string) => page.getByRole("link", { name: `Give to ${name}` })
  const note = page.getByLabel(/^What the agent should know/)
  const chosen = page.getByRole("button", { name: host, exact: true })
  const mine = held(page, host)

  // The page of the Space leads to that of an agent, where the form is open.
  await space()
  await expect(page.getByText("No agent has it yet")).toBeVisible()
  await expect(to("Voltaire")).toBeVisible()
  await to("Ferney").click()
  await expect(page).toHaveURL(/\/agents\/[0-9a-f-]{36}\/profile\?give=[0-9a-f-]{36}$/)
  await expect(chosen).toHaveAttribute("aria-pressed", "true")
  await expect(button(page, "Give to Ferney")).toBeInViewport()
  await button(page, "Not now").click()
  await expect(page).toHaveURL(/\/profile$/)
  await expect(chosen).toHaveCount(0)
  await page.goBack()
  await to("Ferney").click()
  await expect(page.getByText("won’t be able to install system packages")).toBeVisible()
  await note.fill("x".repeat(1001))
  await button(page, "Give to Ferney").click()
  await expect(page.getByText("At most 1000 characters.")).toBeVisible()
  await note.fill("Mind the\nplants.")
  await button(page, "Give to Ferney").click()
  await expect(mine.getByText("Exclusive · Main Space")).toBeVisible()
  await expect(mine.getByText("Mind the\nplants.")).toBeVisible()
  await expect(page).toHaveURL(/\/profile$/)
  await expect(page.getByRole("link", { name: "Add a Space" })).toBeVisible()

  // Nobody else gets it, and the page of the Space leads back here.
  await space()
  await expect(holder(page, "Ferney")).toContainText("Exclusive · Main Space")
  await expect(to("")).toHaveCount(0)
  await holder(page, "Ferney").click()

  await mine.getByRole("button", { name: "Take back" }).click()
  await mine.getByRole("button", { name: "Keep it" }).click()
  await mine.getByRole("button", { name: "Take back" }).click()
  await expect(mine.getByText("What Ferney runs there is ended. Files stay.")).toBeVisible()
  await expect(mine.getByText("This is Ferney’s main Space.")).toBeVisible()
  await mine.getByRole("button", { name: "Take it back from Ferney" }).click()
  await expect(mine).toHaveCount(0)

  // The only one there is is chosen from the start.
  await button(page, "Give it a Space").click()
  await expect(chosen).toHaveAttribute("aria-pressed", "true")
  await page.getByRole("button", { name: /^Authorized/ }).click()
  await expect(page.getByText("can read each other’s files")).toBeVisible()
  await button(page, "Give to Ferney").click()
  await expect(mine.getByText("Authorized")).toBeVisible()
  await expect(mine.getByRole("button", { name: "Make it the main one" })).toHaveCount(0)
  await mine.getByRole("button", { name: "Change" }).click()
  await mine.getByRole("textbox").fill("No plants any more.")
  await mine.getByRole("button", { name: "Save" }).click()
  await expect(mine.getByText("No plants any more.")).toBeVisible()

  // Another can only share it.
  await space()
  await expect(to("Ferney")).toHaveCount(0)
  await to("Voltaire").click()
  await expect(page.getByText("so it can only be authorized")).toBeVisible()
  await expect(page.getByRole("button", { name: /^Exclusive/ })).toHaveCount(0)
  await button(page, "Give to Voltaire").click()
  await expect(mine.getByText("Authorized")).toBeVisible()
  await space()
  await expect(holder(page, "Ferney")).toContainText("Authorized")
  await expect(holder(page, "Voltaire")).toContainText("Authorized")
  await expect(to("")).toHaveCount(0)
})

test("one of several is chosen, and one that is not connected says so", async ({ page }) => {
  const shed = async (name: string) => {
    await page.goto("/admin/spaces")
    await button(page, "Connect a machine").click()
    await page.getByLabel("Host").fill(host)
    // Nobody listens there.
    await page.getByLabel("Port").fill("9")
    await page.getByLabel("Login user").fill(user)
    await page.getByLabel("Name").fill(name)
    await ofMachine(page).click()
    await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible()
  }
  await shed("Shed")
  await shed("Barn")
  await visit(page, "Voltaire")
  await button(page, "Give it a Space").click()
  await expect(button(page, "Give to Voltaire")).toBeDisabled()
  await button(page, "Barn").click()
  await button(page, "Give to Voltaire").click()
  await expect(held(page, "Barn").getByText("Exclusive · Main Space")).toBeVisible()
  // One is left, and it is not the main one until it is made that.
  await button(page, "Give it a Space").click()
  await button(page, "Give to Voltaire").click()
  await expect(held(page, "Shed").getByText("Exclusive")).toBeVisible()
  await held(page, "Shed").getByRole("button", { name: "Make it the main one" }).click()
  await expect(held(page, "Shed").getByText("Exclusive · Main Space")).toBeVisible()
  await expect(held(page, "Barn").getByText("Main Space")).toHaveCount(0)

  for (const name of ["Barn", "Shed"]) {
    // oxlint-disable no-await-in-loop -- one after the other
    await visit(page, "Voltaire")
    await held(page, name).getByRole("link", { name: "Unreachable" }).click()
    await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible()
    await button(page, "Delete this Space").click()
    await button(page, `Delete ${name}`).click()
    await expect(page).toHaveURL("/admin/spaces")
    // oxlint-enable no-await-in-loop
  }
})

test("on a phone everything is in reach", async ({ browser, baseURL }) => {
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const page = await phone.newPage()
  await page.goto("/admin")
  await page.getByRole("link", { name: "Spaces" }).click()
  await button(page, "Connect a machine").click()
  await fits(page)
  await button(page, "Not now").click()
  await page.getByRole("link", { name: host }).click()
  const settings = part(page, "Settings")
  await settings.getByRole("button", { name: "Change" }).click()
  await page.getByLabel("Port").fill("1")
  await expect(page.getByText("confirm the fingerprint again")).toBeVisible()
  await fits(page)
  await page.getByLabel("Port").fill(port)
  await page.getByLabel("Name").fill(long)
  await button(page, "Save").click()
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(long)
  await expect(part(page, "State").getByText("Connected")).toBeVisible()
  await settings.getByRole("button", { name: "New key pair" }).click()
  await settings.getByRole("button", { name: "Delete this Space" }).click()
  await fits(page)
  await page.getByRole("link", { name: "Back" }).click()
  await expect(page.getByRole("link", { name: long })).toBeVisible()
  await fits(page)

  await visit(page, "Voltaire")
  await fits(page)
  await held(page, long).getByRole("button", { name: "Change" }).click()
  await fits(page)
  await button(page, "Leave it").click()
  await held(page, long).getByRole("button", { name: "Take back" }).click()
  await fits(page)
  await phone.close()
})

test("a deleted Space leaves the machine free, if it could be reached", async ({ page }) => {
  const settings = part(page, "Settings")
  await page.goto("/admin/spaces")
  await page.getByRole("link", { name: long }).click()
  await settings.getByRole("button", { name: "Delete this Space" }).click()
  await settings.getByRole("button", { name: `Delete ${long}` }).click()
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
  await expect(settings.getByText("goes on, and files stay")).toBeVisible()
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

const command = (line: string, wait: number | null): [string, object] => [
  "run_command",
  {
    command: line,
    directory: null,
    input: null,
    keep_input: null,
    timeout: null,
    wait,
    space: null,
  },
]

/** Has the agent wait there for a file. */
const until = (file: string) => `until [ -e ${file} ]; do sleep 0.1; done; whoami >> done`

test("an agent works on it, and the page says where", async ({ page }) => {
  await page.goto("/admin/spaces")
  await add(page, "Laptop")
  run(await commands(page).first().innerText())
  await button(page, "It’s the same, confirm").click()
  await expect(part(page, "State").getByText("Connected")).toBeVisible()
  await give(page, "Ferney", "Exclusive")
  await expect(held(page, "Laptop").getByText("Exclusive")).toBeVisible()

  const provider = await connected(page)
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  const log = page.getByRole("log")
  const written = Promise.withResolvers<void>()
  provider.will(
    { calls: [command(until("one"), 100)] },
    { calls: [["say", { text: "The first is done." }]], after: written.promise },
    { calls: [command(until("two"), 0), ["say", { text: "The second takes a while." }]] },
    { calls: [] },
    { calls: [["say", { text: "Now it is done, too." }]] },
  )
  await page.getByRole("textbox").fill("Do both.")
  await page.getByRole("textbox").press("Enter")
  await expect(page.getByText("Ferney is at work on “Laptop”")).toBeVisible({ timeout: 10_000 })
  run("touch one")
  await expect(page.getByText("Ferney is writing")).toBeVisible()
  written.resolve()
  await expect(log.getByText("The second takes a while.")).toBeVisible()
  await expect(page.getByText("Ferney is writing")).toBeHidden()
  run("touch two")
  await expect(log.getByText("Now it is done, too.")).toBeVisible()
  await expect(log.getByText("whoami")).toHaveCount(0)
  expect(run("cat done")).toBe(`${user}\n${user}\n`)
  provider.close()
})

test("the page of a Space shows what agents did there", async ({ page, browser, baseURL }) => {
  const provider = await connected(page)
  await page.goto("/admin/spaces")
  await page.getByRole("main").getByRole("link", { name: "Laptop" }).click()
  const log = part(page, "What agents did here")
  const lines = log.locator("button[aria-expanded]")
  await expect(lines).toHaveCount(2)
  await expect(lines.first()).toContainText("[ -e two ]")
  await expect(log.getByRole("group", { name: "Whose" })).toHaveCount(0)
  const space = page.url()
  await holder(page, "Ferney").click()
  await held(page, "Laptop").getByRole("button", { name: "Change" }).click()
  await page.getByRole("button", { name: /^Authorized/ }).click()
  await expect(page.getByText("This is Ferney’s main Space.")).toBeVisible()
  const save = held(page, "Laptop").getByRole("button", { name: "Save" })
  await save.click()
  await expect(save).toHaveCount(0)
  await expect(held(page, "Laptop").getByText("Authorized")).toBeVisible()
  await visit(page, "Voltaire")
  await button(page, "Give it a Space").click()
  await button(page, "Give to Voltaire").click()
  await expect(held(page, "Laptop").getByText("Authorized")).toBeVisible()
  await page.goto(space)
  await expect(holder(page, "Voltaire")).toContainText("Authorized")

  // Another page is where they are spoken with; this one follows by itself.
  const talk = await page.context().newPage()
  const ask = async (name: string, ...calls: [string, object][]) => {
    provider.will({ calls }, { calls: [["say", { text: `${name} is done.` }]] })
    await talk.goto("/")
    await talk
      .getByRole("navigation", { name: "Main" })
      .getByRole("link", { name, exact: true })
      .click()
    await talk.getByRole("textbox").fill("Go on.")
    await talk.getByRole("textbox").press("Enter")
    await expect(talk.getByRole("log").getByText(`${name} is done.`).last()).toBeVisible()
  }
  const bold = `printf '<b>bold</b>\\n'; exit 3 # ${"wide".repeat(60)}`
  await ask(
    "Ferney",
    command(bold, 100),
    ["edit_file", { path: "poem.txt", old_text: "", new_text: "O sole mio", space: null }],
    command("until [ -e three ]; do sleep 0.1; done; echo at last", 0),
  )
  await expect(lines).toHaveCount(5)
  await expect(lines.nth(0)).toContainText("Running")
  await expect(lines.nth(1)).toContainText(`New file: /home/${user}/poem.txt`)
  await expect(lines.nth(2)).toContainText("Exit code 3")
  await lines.nth(2).click()
  await expect(log.getByText("<b>bold</b>", { exact: true })).toBeVisible()
  await expect(log.getByRole("link", { name: "Your chat with Ferney" })).toBeVisible()
  await expect(log.getByText("O sole mio")).toHaveCount(0)
  await lines.nth(2).click()
  await lines.nth(0).click()
  await expect(log.getByText("It shows here once the command has ended.")).toBeVisible()
  // Its end is told to the agent, who has nothing to say about it.
  provider.will({ calls: [] })
  run("touch three")
  await expect(log.getByText("at last", { exact: true })).toBeVisible()
  await expect(lines.nth(0)).not.toContainText("Running")

  await ask("Voltaire", command("seq 1000 1099", 100))
  await expect(lines).toHaveCount(6)
  // What does not fit begins at its end, where a program says what went wrong.
  await lines.nth(0).click()
  const printed = log.locator("pre", { hasText: "1098" })
  await expect(printed).toBeVisible()
  const { above, below } = await printed.evaluate((pre) => {
    const all = pre.getBoundingClientRect()
    const box = pre.parentElement!.getBoundingClientRect()
    return { above: box.top - all.top, below: all.bottom - box.bottom }
  })
  expect(above).toBeGreaterThan(100)
  expect(below).toBeLessThan(2)
  await lines.nth(0).click()
  const whose = log.getByRole("group", { name: "Whose" })
  await whose.getByRole("button", { name: "Voltaire" }).click()
  await expect(lines).toHaveCount(1)
  await whose.getByRole("button", { name: "All" }).click()
  await expect(lines).toHaveCount(6)

  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const small = await phone.newPage()
  await small.goto(page.url())
  await part(small, "What agents did here")
    .getByRole("button", { name: /Exit code 3/ })
    .click()
  await expect(small.getByText("<b>bold</b>", { exact: true })).toBeVisible()
  await fits(small)
  await phone.close()

  // Taken back, the Space still has it.
  await holder(page, "Voltaire").click()
  await button(page, "Take back").click()
  await button(page, "Take it back from Voltaire").click()
  await expect(held(page, "Laptop")).toHaveCount(0)
  await page.goto(space)
  await expect(holder(page, "Ferney")).toBeVisible()
  await expect(holder(page, "Voltaire")).toHaveCount(0)
  await expect(lines).toHaveCount(6)
  provider.close()
})
