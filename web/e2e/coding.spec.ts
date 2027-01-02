import { expect, type Page, test } from "@playwright/test"

import * as aside from "./aside"
import { installCodingAgents } from "./coding"
import { visit } from "./front"
import { machine } from "./machine"
import { connected, type Step } from "./openrouter"

// Ferney and Voltaire are awake, and no machine is connected. The coding
// agents on it are the program of internal/codingagent/driver/fake, which does
// what it is told, one instruction on each line.
test.describe.configure({ mode: "serial" })

const there = machine("Workshop")
const { user, root, run } = there
test.beforeAll(async ({ request, baseURL }) => {
  there.begin()
  run("mkdir -p code/plants")
  installCodingAgents(user)
  await there.connect(request, baseURL!)
})
test.afterAll(({ request, baseURL }) => there.end(request, baseURL!))

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true })
const side = (page: Page) => page.getByRole("navigation", { name: "Main" })
const box = (page: Page) => page.locator("form textarea")
const log = (page: Page) => page.getByRole("log")
/** The line of each turn, which shows its steps beside the conversation. */
const turns = (page: Page) =>
  log(page).getByRole("button", { name: /^(Codex|Claude Code|Antigravity|Pi).*steps?/ })
const step = (page: Page, name: string | RegExp) => aside.panel(page).getByRole("button", { name })
/** The step that is looked at, which lies over the others in a pane this narrow. */
const shown = (page: Page, name: RegExp) => aside.panel(page).getByRole("heading", { name })
const directory = (page: Page) => page.getByRole("combobox", { name: "Directory" })
// What stands at the foot of the box one opens a room with, each with a menu.
const place = (page: Page) => page.getByRole("button", { name: /^Where it works/ })
const option = (page: Page, name: string | RegExp) => page.getByRole("option", { name })

async function work(page: Page, where: string) {
  await place(page).click()
  await directory(page).fill(where)
  await option(page, /^Work here/).click()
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
  const approvals = details.getByRole("region", { name: "Approvals (3)" })
  await approvals.getByRole("button").click()
  const asked = approvals.getByRole("listitem")
  await expect(asked).toHaveText([
    /c\.txt.*Approved/,
    /echo cut.*Refused/,
    /echo watered.*Approved/,
  ])
  await asked.nth(1).getByRole("button").click()
  await expect(shown(page, /^You refused echo cut/)).toBeVisible()
  await expect(
    aside
      .panel(page)
      .getByText(/Let it grow/)
      .first(),
  ).toBeVisible()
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
  // What it is at is one press away, with all there is to see of it.
  await page
    .locator("form")
    .getByRole("button", { name: /Running sleep 600/ })
    .click()
  await expect(shown(page, /^Running sleep 600/)).toBeVisible()
  // With one of each nobody else can come.
  await box(page).fill("@")
  await expect(page.getByRole("option")).toHaveText([/Ferney/, /Codex/, /everyone/])
  await box(page).fill("")

  const details = await aside.open(page, "Terminal")
  await button(page, "New terminal").click()
  const terminal = details.getByRole("button", { name: /^End / })
  await expect(terminal).toBeVisible()
  await aside.open(page, "Details")
  const remove = await aside.removing(page, "Codex")
  await expect(details.getByText("What it said and did stays here.")).toBeVisible()
  await remove.click()
  await expect(log(page).getByText("You took Codex out")).toBeVisible()
  await expect(turns(page).last()).toContainText("Stopped")
  await expect(button(page, "Stop")).toHaveCount(0)
  await turns(page).last().click()
  await expect(step(page, /sleep 600/)).toBeVisible()
  expect(root(`pgrep -u ${user} -x sleep || true`)).toBe("")
  // The user's own terminal goes on.
  await expect(details.getByRole("tab")).toHaveText(["Steps", "Files", "Terminal", "Details"])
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

test("the context of a coding agent is made shorter when the user wants that", async ({ page }) => {
  await open(page, "Codex", "~/code/plants", "context 120000", "say Ready.")
  await expect(log(page).getByText("Ready.", { exact: true })).toBeVisible()

  // It takes no words with it, and is said to nobody.
  await say(page, "/compact and keep the roses")
  await expect(page.getByRole("alert")).toHaveText("Not sent: /compact takes no further words.")
  await say(page, "/compact")
  await expect(log(page).getByText("Codex compacted its context · 120k →")).toBeVisible()
  await expect(box(page)).toHaveValue("")
  await expect(log(page).getByText("/compact")).toHaveCount(0)

  await say(page, "compacting waits", "say Again.")
  await expect(log(page).getByText("Again.", { exact: true })).toBeVisible()
  const details = await aside.open(page, "Details")
  await details.getByRole("button", { name: "Compact context" }).click()
  await expect(log(page).getByText("Codex is compacting its context")).toBeVisible()
  await button(page, "Stop").click()
  await expect(log(page).getByText("stopped, and left as it was")).toBeVisible()
  await expect(details.getByRole("button", { name: "Compact context" })).toBeEnabled()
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
  run("bash", garden)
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
  // That is not the same as its steps.
  await expect(turns(page)).toHaveAttribute("aria-expanded", "false")

  // Of the turn first what it edited itself, and from there all there is.
  await expect(pane.getByRole("heading").getByRole("button")).toHaveText([
    /^notes.txt/,
    /^ferns.txt/,
  ])
  await pane.getByRole("button", { name: "Show all", exact: true }).click()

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
  await file(/^ferns.txt/).click()
  await pane.getByRole("button", { name: "Go to the step" }).click()
  await expect(shown(page, /^Created ferns.txt/)).toBeVisible()
  await expect(aside.panel(page).getByText("+In the shade")).toBeVisible()
  await pane.getByRole("button", { name: "Back to the steps" }).click()
  await expect(step(page, /^Created ferns.txt/)).toHaveAttribute("aria-current", "true")
  await expect(turns(page).first()).toHaveAttribute("aria-expanded", "true")
  await aside.open(page, "Changes")

  // Another worktree of the repository has changes of its own.
  await pane.getByRole("button", { name: "Worktree spring" }).click()
  await page.getByRole("menuitemradio", { name: /^shade/ }).click()
  await expect(file(/^moss.txt/)).toBeVisible()
  await expect(file(/^roses.txt/)).toHaveCount(0)
  await pane.getByRole("tab", { name: "Files" }).click()
  await expect(pane.getByRole("button", { name: "Worktree shade" })).toBeVisible()
})

test("a subagent has a line in the conversation and a page beside it", async ({ page }) => {
  run("mkdir -p code/pots")
  await open(
    page,
    "Claude Code",
    "~/code/pots",
    "subagent edit clay.txt Water it; say The clay is dry.",
    "background subagent run echo peat; subagent say Peat holds water.; sleep 600",
    "say Both are looked at.",
  )
  await expect(log(page).getByText("Both are looked at.", { exact: true })).toBeVisible()
  // Without its steps being shown, and still there once it is over.
  const lines = log(page).getByRole("button", { name: /^subagent/ })
  await expect(lines).toHaveText([/Done/, /Running/])
  await expect(turns(page)).toHaveAttribute("aria-expanded", "false")

  await lines.first().click()
  const pane = aside.pane(page)
  const steps = pane.getByRole("button", { name: /^Steps/ })
  await expect(pane.getByText("The clay is dry.", { exact: true })).toBeVisible()
  await expect(steps).toHaveAttribute("aria-expanded", "false")
  // The other one is still at work, so what it does is seen at once.
  const others = pane.getByRole("navigation", { name: "Subagents sent out together" })
  await others.getByRole("button").nth(1).click()
  await expect(steps).toHaveAttribute("aria-expanded", "true")
  await expect(pane.getByRole("button", { name: /^Ran echo peat/ })).toBeVisible()
  // What it sent out itself has a page, too, and leads back.
  await pane.getByRole("button", { name: /^subagent.*Done/ }).click()
  await expect(pane.getByText("Peat holds water.", { exact: true })).toBeVisible()
  await pane.getByRole("button", { name: "Back to “subagent”" }).click()

  // Its line hears that it was ended, though its turn was over long before.
  await pane.getByRole("button", { name: "Stop", exact: true }).click()
  await expect(lines).toHaveText([/Done/, /Stopped/])
  await button(page, "Close").click()
  await expect(pane).toBeHidden()

  // A file that one of them changed leads to it among the steps of the turn.
  await aside.open(page, "Edits")
  await pane
    .getByRole("heading")
    .getByRole("button", { name: /^clay.txt/ })
    .click()
  await pane.getByRole("button", { name: "Go to the step" }).click()
  await expect(step(page, /^subagent.*Done/)).toBeVisible()
  await expect(turns(page)).toHaveAttribute("aria-expanded", "true")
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

test("lines of a file are put among the words, and lead back to it", async ({ page }) => {
  await open(page, "Codex", "~/code/garden", "say Ready.")
  await expect(log(page).getByText("Ready.", { exact: true })).toBeVisible()
  const pane = await aside.open(page, "Files")
  await pane.getByRole("button", { name: /^beds/ }).click()
  await pane.getByRole("button", { name: /^roses.txt/ }).click()
  await pane.getByRole("button", { name: "Quote line 3", exact: true }).click()
  await pane.getByRole("button", { name: "Quote line 38", exact: true }).click()
  await aside.open(page, "Changes")
  await pane.getByRole("button", { name: /^roses.txt/ }).click()
  await pane.getByRole("button", { name: "Quote removed line 20" }).click()
  // The cursor is below them.
  await page.keyboard.type("say Why?")
  const written = [
    "> beds/roses.txt:3\n> `rose 3`",
    "> beds/roses.txt:38\n> `rose 38`",
    "> beds/roses.txt:20 (removed line)\n> `rose 20`",
    "say Why?",
  ].join("\n\n")
  await expect(box(page)).toHaveValue(written)
  await page.keyboard.press("Enter")
  await expect(log(page).getByText("Why?", { exact: true })).toBeVisible()

  await page.reload()
  const line = (number: number) =>
    log(page).getByRole("button", { name: `beds/roses.txt:${number}`, exact: true })
  await expect(line(20)).toBeVisible()
  const last = aside.panel(page).getByText("rose 38", { exact: true })
  await line(38).click()
  await expect(last).toBeInViewport()
  await line(3).click()
  await expect(last).not.toBeInViewport()
  await expect(aside.panel(page).getByText("rose 3", { exact: true })).toBeInViewport()
})

test("a file is found after an @, and the message leads to it", async ({ page }) => {
  await open(page, "Codex", "~/code/garden", "say Ready.")
  await expect(log(page).getByText("Ready.", { exact: true })).toBeVisible()
  await box(page).focus()
  await page.keyboard.type("say Water @ROSES")
  await expect(option(page, "beds/roses.txt")).toHaveAttribute("aria-selected", "true")
  await page.keyboard.press("Enter")
  await expect(box(page)).toHaveValue("say Water @beds/roses.txt ")
  await page.keyboard.type("today")
  await page.keyboard.press("Enter")
  await expect(log(page).getByText("Water @beds/roses.txt today", { exact: true })).toBeVisible()

  await page.reload()
  await log(page).getByRole("button", { name: "@beds/roses.txt", exact: true }).click()
  await expect(aside.panel(page).getByText("rose 3", { exact: true })).toBeVisible()
})

test("an agent brings one into its own Space, where it asks nobody", async ({ page }) => {
  const provider = await connected(page)
  const will = (tool: string, args: object) =>
    provider.willAs("birds/swift-1", { calls: [[tool, args]] })
  await there.give(page, "Exclusive")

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
  await expect(details.getByRole("button", { name: /^Whether it asks first/ })).toHaveCount(0)
  const model = details.getByRole("button", { name: /^Model/ })
  await model.click()
  await option(page, /Fake-small/).click()
  await page.keyboard.press("Escape")
  await expect(model).toContainText("Fake-small")
  await expect(details.getByText("This is Ferney’s own Space.")).toBeVisible()
  await expect(details.getByText("Nothing Codex does there needs your approval.")).toBeVisible()
  // What is left of the quota is told there as anywhere.
  await expect(details.getByRole("heading", { name: "Quota left · Pro" })).toBeVisible()
  await expect(details.getByText("10% left")).toBeAttached()

  // It works there only while Ferney is here, and has the Space.
  await (await aside.removing(page, "Ferney")).click()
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

/** Signs out of two of them, and takes one away. Its vendor's installer would bring it back,
 * which nobody is asked for here. */
function lack() {
  const out = JSON.stringify({ codex: { signed_out: true }, claude: { signed_out: true } })
  run(`mkdir -p .fake-coding && cat > .fake-coding/settings.json`, out)
  const bin = "$HOME/.local/bin"
  run(
    `mv ${bin}/claude ${bin}/kept && cat > ${bin}/curl && chmod 755 ${bin}/curl`,
    `#!/bin/sh\necho 'mv ${bin}/kept ${bin}/claude'\n`,
  )
}

test("what a machine lacks is put right beside a new room, and its terminal finds the directory", async ({
  page,
  request,
  baseURL,
}) => {
  lack()
  await there.lookAgain(request, baseURL!)
  await page.goto("/rooms/new")
  await button(page, "Claude Code").click()
  await work(page, "~/code/plants")
  const pane = aside.pane(page)
  await button(page, "Install").click()
  // One thing after the other, with nothing to press between them.
  await expect(pane.getByRole("heading", { name: "Sign in to Claude Code" })).toBeVisible()
  const terminal = page.frameLocator("iframe").getByRole("main")
  await expect(terminal).toContainText("Paste code here")
  await expect(terminal.getByRole("status")).toHaveCount(0)
  await page.keyboard.type("right\n")
  await expect(pane).toBeHidden()
  await expect(page.getByText("It works in ~/code/plants on Workshop.")).toBeVisible()
  await expect(box(page)).toBeFocused()

  await page.keyboard.press("Control+`")
  await expect(terminal).toContainText("plants$")
  await expect(terminal.getByRole("status")).toHaveCount(0)
  await page.keyboard.type("mkdir seeds; cd seeds\n")
  await expect(terminal).toContainText("seeds$")
  await place(page).click()
  await expect(option(page, /^seeds/)).toHaveAttribute("aria-selected", "true")
  await page.keyboard.press("Enter")
  await expect(page.getByText("It works in ~/code/plants/seeds on Workshop.")).toBeVisible()

  await button(page, "Codex").click()
  await button(page, "Sign in").click()
  await expect(pane).toContainText("FAKE-CODE1")
  run("cat > .fake-coding/code-entered", "yes")
  await expect(pane).toBeHidden()
  await say(page, "say Hello")
  await expect(page).toHaveURL(/\/rooms\/[0-9a-f-]{36}$/)
})

test("one installs the coding agents and signs in on the page of an agent", async ({ page }) => {
  lack()
  // As with a machine of the user's own, so with one that is an agent's alone.
  await there.give(page, "Exclusive")
  await visit(page, "Ferney")
  const one = (name: string) => page.getByRole("listitem", { name, exact: true })
  await button(page, "Look again").click()
  await expect(one("Pi")).toContainText("Signed in")
  await expect(one("Claude Code")).toContainText("Not installed")

  const [installer] = await Promise.all([
    page.waitForEvent("popup"),
    page.getByRole("link", { name: "Install Claude Code" }).click(),
  ])
  await installer.waitForEvent("close")
  await expect(one("Claude Code")).toContainText("Not signed in")

  const [terminal] = await Promise.all([
    page.waitForEvent("popup"),
    page.getByRole("link", { name: "Sign in to Claude Code" }).click(),
  ])
  // What the last attempt left may still be on the screen, and nothing that is typed goes
  // through before the terminal is connected, which the page says meanwhile.
  const asked = async () => {
    await expect(terminal.getByRole("main")).toContainText("Paste code here")
    await expect(terminal.getByRole("status")).toHaveCount(0)
  }
  await asked()
  await terminal.keyboard.type("wrong\n")
  await expect(terminal.getByText("Claude Code is not signed in yet.")).toBeVisible()
  await button(terminal, "Try again").click()
  await asked()
  await Promise.all([terminal.waitForEvent("close"), terminal.keyboard.type("right\n")])
  await expect(one("Claude Code")).toContainText("This week 10% left")

  await button(page, "Sign in to Codex").click()
  await expect(one("Codex")).toContainText("FAKE-CODE1")
  run("cat > .fake-coding/code-entered", "yes")
  await expect(one("Codex")).toContainText("5 hours 88% left")
  await expect(one("Codex")).not.toContainText("FAKE-CODE1")
})
