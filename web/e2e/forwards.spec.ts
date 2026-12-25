import { execFileSync } from "node:child_process"
import { randomBytes } from "node:crypto"

import { expect, type Page, test } from "@playwright/test"

import { ofMachine } from "./admin"
import { give, visit } from "./front"
import { connected } from "./openrouter"
import { session } from "./session"

// Ferney is awake. The machine is the one `mise run test-ssh` starts, with a user of
// this test's own. A browser takes every name below localhost for this computer.
test.describe.configure({ mode: "serial" })

const { hostname: host, port } = new URL(process.env.LETTERATI_TEST_SSH_URL!)
const user = `wl${randomBytes(4).toString("hex")}`
/** Another one than what other tests listen at there. */
const at = 20000 + Math.floor(Math.random() * 10000)

const root = (script: string) =>
  execFileSync("docker", ["exec", "letterati-test-ssh", "sh", "-c", script], { encoding: "utf8" })
const run = (command: string, input?: string) =>
  execFileSync("docker", ["exec", "-i", "letterati-test-ssh", "su", "-", user, "-c", command], {
    encoding: "utf8",
    input,
  })

/** A page, and at /live something that does not end. */
const program = `use IO::Socket::INET; $/ = "\\r\\n"; $SIG{CHLD} = "IGNORE";
my $s = IO::Socket::INET->new(LocalAddr => "127.0.0.1", LocalPort => ${at}, Listen => 9, ReuseAddr => 1) or die;
while (my $c = $s->accept) {
  next if fork;
  my $path = (split " ", <$c>)[1];
  while (<$c>) { last if $_ eq $/ }
  print $c "HTTP/1.1 200 OK\\r\\nConnection: close\\r\\nContent-Type: text/html\\r\\n\\r\\n";
  if ($path eq "/live") { while (syswrite $c, "on\\n") { select undef, undef, undef, 0.1 } }
  print $c "<h1>The garden</h1><p>$path</p>";
  exit;
}`

test.beforeAll(() => {
  root(`useradd --create-home --shell /bin/bash ${user} && passwd -d ${user}`)
  run("mkdir site && cat > site/index.html", "<h1>First words</h1>")
  run("cat > site/.env", "KEY=1")
  run("cat > garden.pl", program)
  run("nohup perl garden.pl >/dev/null 2>&1 &")
})
test.afterAll(() => {
  root(`pkill -KILL -u ${user}; sleep 0.2; userdel --force --remove ${user}`)
})

/** A browser that is not logged in. A new context has the session otherwise. */
const nobody = { cookies: [], origins: [] }

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole("heading", { name, level: 1 })
/** A link on the page of the agent. */
const row = (page: Page, name: string) =>
  page
    .getByRole("group", { name: "Greenhouse", exact: true })
    .getByRole("listitem", { name, exact: true })
const more = async (page: Page, name: string, what: string) => {
  await button(page, `More actions for ${name}`).click()
  await page.getByRole("menuitem", { name: what }).click()
}
const link = (name: string, baseURL: string) => {
  const u = new URL(baseURL)
  return `http://${name}.links.localhost:${u.port}/`
}

test("an agent opens links, and the user finds them on its page", async ({ page, baseURL }) => {
  await page.goto("/admin/spaces")
  await button(page, "Connect a machine").click()
  await page.getByLabel("Host").fill(host)
  await page.getByLabel("Port").fill(port)
  await page.getByLabel("Login user").fill(user)
  await page.getByLabel("Name").fill("Greenhouse")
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

  const provider = await connected(page)
  const command = `letterati forward open ${at} --name garden; letterati forward serve site`
  provider.will(
    { calls: [["run_command", { command, wait: 60, space: "Greenhouse" }]] },
    { calls: [["say", { text: "Two links for you." }]] },
  )
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await page.locator("form textarea").fill("Show me the garden.")
  await page.locator("form textarea").press("Enter")
  await expect(page.getByRole("log").getByText("Two links for you.")).toBeVisible()
  expect(provider.shown()).toContain(link("garden", baseURL!))
  expect(provider.shown()).toContain(link("site", baseURL!))
  provider.close()

  await visit(page, "Ferney")
  await expect(row(page, "garden")).toContainText(`Port ${at}`)
  await expect(row(page, "site")).toContainText(`/home/${user}/site`)
  await expect(row(page, "garden").getByRole("link")).toHaveAttribute(
    "href",
    link("garden", baseURL!),
  )
})

test("a private link opens for the user, who is signed in", async ({ page, browser, baseURL }) => {
  await page.goto(`${link("garden", baseURL!)}beds?row=2`)
  await expect(heading(page, "The garden")).toBeVisible()
  await expect(page.getByText("/beds?row=2")).toBeVisible()
  expect(page.url()).toBe(`${link("garden", baseURL!)}beds?row=2`)

  // Another browser is asked to log in, and learns nothing.
  const other = await browser.newContext({ baseURL, storageState: nobody, reducedMotion: "reduce" })
  const stranger = await other.newPage()
  await stranger.goto(link("garden", baseURL!))
  await expect(stranger.getByLabel("Login code")).toBeVisible()
  expect(new URL(stranger.url()).origin).toBe(baseURL)
  await expect(stranger.getByText("The garden")).toHaveCount(0)
  await other.close()
})

test("what a link shows gets nowhere near Letterati", async ({ page, baseURL }) => {
  // Signed in at both.
  await page.goto(link("site", baseURL!))
  await expect(heading(page, "First words")).toBeVisible()
  await page.goto(link("garden", baseURL!))
  await expect(heading(page, "The garden")).toBeVisible()
  const got = await page.evaluate(async (core) => {
    const call = (credentials: RequestCredentials, mode: RequestMode, type: string) =>
      fetch(`${core}/rpc/letterati.v1.AgentService/ListAgents`, {
        method: "POST",
        credentials,
        mode,
        headers: { "content-type": type },
        body: "{}",
      }).then(
        async (res) => `${res.type} ${res.status} ${await res.text()}`,
        () => "refused",
      )
    const own = await fetch("/rpc/letterati.v1.AgentService/ListAgents", { method: "POST" })
    return {
      cookie: document.cookie,
      json: await call("include", "cors", "application/json"),
      plain: await call("include", "no-cors", "text/plain"),
      own: await own.text(),
    }
  }, baseURL!)
  expect(got.cookie).toBe("")
  expect(got.json).toBe("refused")
  // The browser sends it and shows the page nothing of the answer.
  expect(got.plain).toBe("opaque 0 ")
  // At its own address there is only what the agent made.
  expect(got.own).toContain("The garden")

  // Nor does it get to what another private link shows.
  const next = await page.evaluate(
    (url) =>
      fetch(url, { credentials: "include" }).then(
        () => "read",
        () => "refused",
      ),
    link("site", baseURL!),
  )
  expect(next).toBe("refused")
})

test("files are read anew, and dot files not at all", async ({ page, baseURL }) => {
  await page.goto(link("site", baseURL!))
  await expect(heading(page, "First words")).toBeVisible()
  run("cat > site/index.html", "<h1>Second words</h1>")
  await page.reload()
  await expect(heading(page, "Second words")).toBeVisible()
  const res = await page.goto(`${link("site", baseURL!)}.env`)
  expect(res!.status()).toBe(404)
  await expect(heading(page, "No such file")).toBeVisible()
})

test("a public link opens for anybody, until it is private again", async ({
  page,
  browser,
  baseURL,
}) => {
  const other = await browser.newContext({ baseURL, storageState: nobody, reducedMotion: "reduce" })
  const stranger = await other.newPage()
  await visit(page, "Ferney")
  await more(page, "garden", "Make public")
  await expect(row(page, "garden")).toContainText("without signing in")
  await row(page, "garden").getByRole("button", { name: "Cancel" }).click()
  await expect(row(page, "garden").getByText("Public", { exact: true })).toHaveCount(0)
  await more(page, "garden", "Make public")
  await row(page, "garden").getByRole("button", { name: "Make public" }).click()
  await expect(row(page, "garden").getByText("Public", { exact: true })).toBeVisible()

  await stranger.goto(link("garden", baseURL!))
  await expect(heading(stranger, "The garden")).toBeVisible()

  // Whoever is nobody here does not learn why it does not open.
  run("pkill -f garden.pl")
  await stranger.reload()
  await expect(heading(stranger, "Not available now")).toBeVisible()
  await expect(stranger.locator("body")).not.toContainText(/Greenhouse|Ferney|\d{5}/)
  await page.goto(link("garden", baseURL!))
  // The user came as anybody does, and signs in to see why.
  await page.getByRole("link", { name: "Sign in to Letterati for details" }).click()
  await expect(heading(page, "Nothing listens at this port")).toBeVisible()
  await expect(page.getByText("Greenhouse")).toBeVisible()
  run("nohup perl garden.pl >/dev/null 2>&1 &")

  await visit(page, "Ferney")
  await more(page, "garden", "Make private")
  await expect(row(page, "garden").getByText("Public", { exact: true })).toHaveCount(0)
  await stranger.goto(link("garden", baseURL!))
  await expect(stranger.getByLabel("Login code")).toBeVisible()
  await other.close()
})

test("closing one cuts off what is open", async ({ browser, page, baseURL }) => {
  const context = await browser.newContext({
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const open = await context.newPage()
  await open.goto(link("garden", baseURL!))
  await expect(heading(open, "The garden")).toBeVisible()
  await open.evaluate(() => {
    document.body.textContent = "waiting"
    void (async () => {
      const reader = (await fetch("/live")).body!.getReader()
      try {
        // oxlint-disable-next-line no-await-in-loop -- one piece after another
        while (!(await reader.read()).done) document.body.textContent = "live"
      } finally {
        document.body.textContent = "cut off"
      }
    })()
  })
  await expect(open.getByText("live")).toBeVisible()

  await visit(page, "Ferney")
  await more(page, "garden", "Close")
  await row(page, "garden").getByRole("button", { name: "Close" }).click()
  await expect(row(page, "garden")).toHaveCount(0)
  await expect(open.getByText("cut off")).toBeVisible()
  await open.reload()
  await expect(heading(open, "No such link")).toBeVisible()
  await context.close()
  await expect(row(page, "site")).toBeVisible()
})
