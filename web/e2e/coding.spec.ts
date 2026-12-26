import { execFileSync } from "node:child_process"
import { randomBytes } from "node:crypto"

import { expect, type Page, test } from "@playwright/test"

import { ofMachine } from "./admin"
import * as aside from "./aside"
import { installCodingAgents } from "./coding"
import { give, visit } from "./front"
import { connected, type Step } from "./openrouter"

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
  run("mkdir -p code/plants")
  installCodingAgents(user)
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

test("a coding agent asks, and is approved or refused", async ({ page }) => {
  await open(
    page,
    "Codex",
    "~/code/plants",
    "ask echo watered > a.txt",
    "ask echo cut > b.txt",
    "askedit c.txt grown",
    "say That is all.",
  )
  const asks = page.getByRole("region", { name: /Codex/ }).filter({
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
  await expect(log(page).getByRole("article", { name: "Message from Codex" })).toBeVisible()
  await expect(side(page).getByText("Waiting")).toHaveCount(0)
  expect(run("cd code/plants && cat a.txt c.txt && ls && rm *")).toBe(
    "watered\ngrown\na.txt\nc.txt\n",
  )
  // All of it stands beside the room, the latest first, and leads to its step.
  const details = await aside.open(page, "Details")
  const asked = details.getByRole("region", { name: "Approvals (3)" }).getByRole("listitem")
  await expect(asked).toHaveText([
    /c\.txt.*Approved/,
    /echo cut.*Refused/,
    /echo watered.*Approved/,
  ])
  await asked.nth(1).getByRole("button").click()
  await expect(step(page, /^You refused echo cut/)).toBeVisible()
  await expect(log(page).getByText("Let it grow").first()).toBeVisible()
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

test("one of the things that go on is ended from beside the room", async ({ page }) => {
  await open(
    page,
    "Claude Code",
    "~/code/plants",
    "background sleep 7001",
    "background sleep 7002",
    "say Both run.",
  )
  await expect(log(page).getByText("Both run.", { exact: true })).toBeVisible()
  await expect(page.getByText("2 things still running in the background")).toBeVisible()
  await button(page, "Show").click()
  const running = aside.pane(page).getByRole("region", { name: /^Running/ })
  await running.getByRole("button", { name: "Stop sleep 7001" }).click()
  await expect(running).toHaveAccessibleName("Running (1)")
  await expect(running.getByRole("listitem")).toHaveText(/^sleep 7002/)
  expect(run("pgrep -af '^sleep 700' || true")).toMatch(/^\d+ sleep 7002\n$/)
  await running.getByRole("button", { name: "Stop sleep 7002" }).click()
  await expect(running).toHaveCount(0)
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
