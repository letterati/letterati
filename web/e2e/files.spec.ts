import { execFileSync } from "node:child_process"
import { randomBytes } from "node:crypto"
import { readFileSync } from "node:fs"

import { expect, type Locator, type Page, test } from "@playwright/test"

import { ofMachine } from "./admin"
import { give } from "./front"
import { installCodingAgents } from "./coding"
import { connected } from "./openrouter"

// Ferney and Voltaire are awake. The core takes files of 2 MB at most. The
// machine is the one `mise run test-ssh` starts, with a user of this test's own.
test.describe.configure({ mode: "serial" })

const { hostname: host, port } = new URL(process.env.LETTERATI_TEST_SSH_URL!)
const user = `wf${randomBytes(4).toString("hex")}`

const root = (script: string) =>
  execFileSync("docker", ["exec", "letterati-test-ssh", "sh", "-c", script], { encoding: "utf8" })
const run = (command: string, input?: Buffer) =>
  execFileSync("docker", ["exec", "-i", "letterati-test-ssh", "su", "-", user, "-c", command], {
    encoding: "utf8",
    input,
  })

test.beforeAll(() => {
  root(`useradd --create-home --shell /bin/bash ${user} && passwd -d ${user}`)
  run("mkdir -p code/garden")
  installCodingAgents(user, ["codex"])
})
test.afterAll(() => {
  root(`pkill -KILL -u ${user}; sleep 0.2; userdel --force --remove ${user}`)
})

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true })
const side = (page: Page) => page.getByRole("navigation", { name: "Main" })
const box = (page: Page) => page.locator("form textarea")
const log = (page: Page) => page.getByRole("log")
const mine = (page: Page) => log(page).getByRole("article", { name: "Your message" }).last()
const said = (page: Page, by: string) =>
  log(page).getByRole("article", { name: `Message from ${by}` })
/** What goes along with what is being written. */
const going = (page: Page) => page.getByRole("list", { name: "Files" }).getByRole("listitem")
const choose = (page: Page, ...files: { name: string; mimeType: string; buffer: Buffer }[]) =>
  page.locator("input[type=file]").setInputFiles(files)

const text = (name: string, of = "Nothing much.") => ({
  name,
  mimeType: "text/plain",
  buffer: Buffer.from(of),
})
/** A picture of the page itself. */
async function picture(page: Page, name: string, width = 300, height = 200) {
  const buffer = await page.screenshot({ clip: { x: 0, y: 0, width, height } })
  return { name, mimeType: "image/png", buffer }
}

/** Whether a picture is really there to be seen. */
const drawn = (at: Locator) =>
  expect
    .poll(() => at.locator("img").evaluate((img: HTMLImageElement) => img.naturalWidth))
    .toBeGreaterThan(0)

/** Its link also says when the agent works, or cannot go on: it may still be at
 * what the test before told it. */
const agent = (page: Page) =>
  side(page)
    .getByRole("link", { name: /^Ferney/ })
    .click()

test("a machine is there for the agent", async ({ page }) => {
  await page.goto("/admin/spaces")
  await button(page, "Connect a machine").click()
  await page.getByLabel("Host").fill(host)
  await page.getByLabel("Port").fill(port)
  await page.getByLabel("Login user").fill(user)
  await page.getByLabel("Name").fill("Garden")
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
  await give(page, "Ferney", "Authorized")
  await expect(page.getByRole("group", { name: "Garden", exact: true })).toBeVisible()
})

test("a picture and a file go to the agent, which answers with one", async ({ page }) => {
  const provider = await connected(page)
  await agent(page)
  const view = await picture(page, "view.png", 1000, 500)
  run("cat > 'code/garden/the plan.png'", view.buffer)
  provider.will({
    calls: [
      [
        "say",
        { text: "Here is mine.", files: ["code/garden/the plan.png"], space: "Garden", to: null },
      ],
    ],
  })
  const script = "<script>document.title = 'run'</script>"
  await choose(page, view, { ...text("page.html", script), mimeType: "text/html" })
  await expect(going(page)).toHaveText([/view\.png\d+ kB/, /page\.html0\.1 kB/])
  await box(page).fill("What do you see?")
  await box(page).press("Enter")
  await expect(going(page)).toHaveCount(0)
  await expect(mine(page)).toContainText("What do you see?")
  await drawn(mine(page).getByRole("button", { name: "View view.png" }))

  // Of a page somebody sent nothing is ever shown, only saved.
  const link = mine(page).getByRole("link", { name: "Download page.html" })
  const [download] = await Promise.all([page.waitForEvent("download"), link.click()])
  expect(download.suggestedFilename()).toBe("page.html")
  expect(readFileSync(await download.path(), "utf8")).toBe(script)
  const { headers } = await page.evaluate(
    async (href) => {
      const res = await fetch(href.replace("?download", ""))
      return { headers: Object.fromEntries(res.headers) }
    },
    (await link.getAttribute("href"))!,
  )
  expect(headers).toMatchObject({
    "content-type": "application/octet-stream",
    "x-content-type-options": "nosniff",
    "content-disposition": "attachment; filename=page.html",
  })

  const answer = said(page, "Ferney").last()
  await expect(answer).toContainText("Here is mine.")
  await drawn(answer)
  const open = answer.getByRole("button", { name: "View the plan.png" })
  // The model saw the picture, and learned of the other one.
  expect(provider.shown()).toContain("data:image/")
  expect(provider.shown()).toContain("page.html")

  // It opens and closes with the keyboard too, and one is where one was.
  await open.press("Enter")
  const large = page.getByRole("dialog", { name: "the plan.png" })
  await expect(large.getByRole("img", { name: "the plan.png" })).toBeVisible()
  await expect(button(page, "Next picture")).toHaveCount(0)
  await page.keyboard.press("Escape")
  await expect(large).toBeHidden()
  await expect(open).toBeFocused()
  provider.close()
})

test("what did not arrive says why, and is sent again", async ({ page }) => {
  const provider = await connected(page)
  await agent(page)
  let broken = true
  const waiting = Promise.withResolvers<void>()
  await page.route("**/files/?name=*", async (route) => {
    if (broken) return route.abort()
    await waiting.promise
    return route.continue()
  })
  await choose(page, text("notes.txt"), { ...text("huge.bin"), buffer: Buffer.alloc(3 << 20) })
  await expect(going(page)).toHaveText([/notes\.txtIt didn’t arrive/, /huge\.binToo big: 2 MB/])
  await expect(page.getByRole("button", { name: /^Send .* again$/ })).toHaveCount(1)
  await box(page).fill("These, please.")
  await box(page).press("Enter")
  await expect(page.getByText("A file didn’t arrive.")).toBeVisible()
  await expect(box(page)).toHaveValue("These, please.")

  await button(page, "Take away huge.bin").click()
  broken = false
  await button(page, "Send notes.txt again").click()
  await expect(going(page)).toHaveText(/notes\.txt\d+% of/)
  await box(page).press("Enter")
  await expect(page.getByText("The files are not there yet.")).toBeVisible()
  waiting.resolve()
  await expect(going(page)).toHaveText(/notes\.txt0\.1 kB/)
  await expect(page.getByText("The files are not there yet.")).toBeHidden()

  // The words and what goes along wait for another day.
  await page.reload()
  await expect(going(page)).toHaveText(/notes\.txt/)
  await expect(box(page)).toHaveValue("These, please.")
  // The core hears it, but its answer gets lost.
  await page.route(/ConversationService\/Say$/, async (route) => {
    await route.fetch()
    await route.abort()
  })
  provider.will({ calls: [["say", { text: "They came." }]] })
  await button(page, "Send").click()
  await expect(mine(page).getByRole("link", { name: "Download notes.txt" })).toBeVisible()
  await page.reload()
  await expect(page.getByText("Not delivered")).toHaveCount(0)
  await expect(log(page).getByText("These, please.")).toHaveCount(1)
  await expect(log(page).getByRole("link", { name: "Download notes.txt" })).toHaveCount(1)
  // It wakes some seconds later, and would take the answer meant for another test.
  await expect(said(page, "Ferney").last()).toContainText("They came.")
  provider.close()
})

test("a coding agent finds a file on its machine, and sends one", async ({ page }) => {
  await page.goto("/rooms/new")
  await button(page, "Codex").click()
  await page.getByRole("button", { name: /^Where it works/ }).click()
  const directory = page.getByRole("combobox", { name: "Directory" })
  await directory.fill("~/code/garden")
  // The first closes what is offered while one types.
  await expect(async () => {
    await page.keyboard.press("Escape")
    await expect(directory).toBeHidden({ timeout: 500 })
  }).toPass()
  await choose(page, text("seeds.txt", "Poppies."))
  await expect(going(page)).toHaveText(/seeds\.txt0\.1 kB/)
  await box(page).fill(
    [
      'run cp "$(ls ~/.letterati/files/*/*/seeds.txt)" mine.txt',
      'call room_say {"text":"","files":["mine.txt"]}',
      "say Sown.",
    ].join("\n"),
  )
  await box(page).press("Enter")
  await expect(log(page).getByText("Sown.", { exact: true })).toBeVisible({ timeout: 15_000 })
  const link = said(page, "Codex").getByRole("link", { name: "Download mine.txt" })
  const [download] = await Promise.all([page.waitForEvent("download"), link.click()])
  expect(readFileSync(await download.path(), "utf8")).toBe("Poppies.")
})
