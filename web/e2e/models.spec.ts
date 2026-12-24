import { createServer } from "node:http"
import type { AddressInfo } from "node:net"
import { json } from "node:stream/consumers"

import { expect, test } from "@playwright/test"

// There is one choice of model in the core.
test.describe.configure({ mode: "serial" })

// Refused requests are errors in the console too, so this looks only for what
// the security policy blocked.
test.beforeEach(({ page }) => {
  page.on("console", (m) => {
    if (m.text().includes("Content Security Policy")) throw new Error(`console: ${m.text()}`)
  })
})

/** Speaks as much of a provider's API as the core asks for, and takes the key
 * "good". */
const provider = createServer((req, res) => {
  const good = req.headers["x-api-key"] === "good" || req.headers.authorization === "Bearer good"
  res.writeHead(good ? 200 : 401, { "content-type": "application/json" })
  res.end(
    JSON.stringify(
      good
        ? { data: [{ id: "swift-1" }, { id: "swift-2" }] }
        : { error: { message: "This key was revoked" } },
    ),
  )
})
let url = ""
test.beforeAll(async () => {
  await new Promise<void>((done) => {
    provider.listen(0, "127.0.0.1", done)
  })
  url = `http://127.0.0.1:${(provider.address() as AddressInfo).port}`
})
test.afterAll(() => {
  provider.close()
})

test("an API key is checked, gives a model to choose from, and can be removed", async ({
  page,
}) => {
  await page.goto("/admin/models")
  await expect(page.getByText("Connect a provider first")).toBeVisible()
  const row = page.getByRole("group", { name: "OpenAI", exact: true })
  await row.getByRole("button", { name: "Connect" }).click()
  await expect(row.getByLabel("API key")).toBeFocused()

  await row.getByLabel("API key").fill("good")
  await row.getByLabel("API address").fill("nowhere")
  await row.getByRole("button", { name: "Connect" }).click()
  await expect(row.getByText("This has to be a full address")).toBeVisible()

  await row.getByLabel("API address").fill(url)
  await row.getByLabel("API key").fill("bad")
  await row.getByRole("button", { name: "Connect" }).click()
  await expect(row.getByText("OpenAI did not accept this API key.")).toBeVisible()
  await expect(row.getByText("This key was revoked")).toBeVisible()

  await row.getByLabel("API key").fill("good")
  await row.getByRole("button", { name: "Connect" }).click()
  await expect(row.getByText("Connected")).toBeVisible()
  const chat = page.getByRole("combobox", { name: "Default" })
  await expect(chat).toHaveValue(/swift/)

  await chat.fill("2")
  await page.getByRole("option", { name: "swift-2" }).click()
  await expect(chat).toHaveValue("swift-2")
  await page.reload()
  await expect(chat).toHaveValue("swift-2")

  await row.getByRole("button", { name: "Disconnect" }).click()
  await row.getByRole("button", { name: "Keep it" }).click()
  await row.getByRole("button", { name: "Disconnect" }).click()
  await row.getByRole("button", { name: "Disconnect OpenAI" }).click()
  await expect(page.getByText("Connect a provider first")).toBeVisible()
})

/** A program on somebody's own computer: it has no list of its models, wants no
 * key, and takes its time to load one. */
function computer() {
  const { promise: loaded, resolve: load } = Promise.withResolvers<void>()
  const server = createServer(async (req, res) => {
    if (req.url !== "/v1/chat/completions") {
      res.writeHead(404, { "content-type": "text/plain" })
      return void res.end("404 page not found")
    }
    const asked = (await json(req)) as { model: string; tools: { function: { name: string } }[] }
    if (asked.model === "swift:7b") await loaded
    const calls = { index: 0, id: "a", function: { name: asked.tools[0]!.function.name } }
    const delta = asked.model === "mute:2b" ? { content: "I can." } : { tool_calls: [calls] }
    res.writeHead(200, { "content-type": "text/event-stream" })
    res.end(`data: ${JSON.stringify({ choices: [{ delta, finish_reason: "stop" }] })}\n\n`)
  })
  return { server, load }
}

test("a compatible provider is given by its address, and its model by its name", async ({
  page,
}) => {
  const { server, load } = computer()
  await new Promise<void>((done) => {
    server.listen(0, "127.0.0.1", done)
  })
  await page.goto("/admin/models")
  const add = page.getByRole("group", { name: "OpenAI-compatible API" })
  await add.getByRole("button", { name: "Connect" }).click()
  await expect(add.getByLabel("Name")).toBeFocused()
  await add.getByLabel("API address").fill("localhost:11434")
  await add.getByLabel("Context length").fill("8,192")
  await add.getByRole("button", { name: "Connect" }).click()
  await expect(add.getByText("Give it a name")).toBeVisible()
  await expect(add.getByText("There has to be room for a conversation")).toBeVisible()
  await add.getByLabel("Name").fill("My computer")
  await add.getByLabel("Context length").fill("32768")
  await add.getByRole("button", { name: "Connect" }).click()
  await expect(add.getByText("This has to be a full address")).toBeVisible()
  const at = `http://127.0.0.1:${(server.address() as AddressInfo).port}/v1`
  await add.getByLabel("API address").fill(at)
  await add.getByRole("button", { name: "Connect" }).click()
  const row = page.getByRole("group", { name: "My computer" })
  await expect(row.getByText(at)).toBeVisible()

  // Nothing is chosen by itself, and one that calls no tools is not chosen.
  const chat = page.getByRole("combobox", { name: "Default" })
  await expect(chat).toHaveValue("")
  await expect(page.getByText("My computer has no list of its models")).toBeVisible()
  await chat.fill("mute:2b")
  await page.getByRole("option", { name: "mute:2b" }).click()
  await expect(page.getByText("This model did not call a tool")).toBeVisible()
  await expect(chat).toHaveValue("")
  await chat.fill("swift:7b")
  await chat.press("Enter")
  await expect(page.getByText("Trying whether swift:7b can call tools")).toBeVisible()
  load()
  await expect(page.getByText("Trying whether")).toBeHidden()
  await page.reload()
  await expect(chat).toHaveValue("swift:7b")

  // Another name takes the place of the one that is chosen, or is given up again.
  await chat.fill("mute:2b")
  await expect(page.getByRole("option")).toHaveText(["mute:2b"])
  await expect(chat).toHaveValue("mute:2b")
  await chat.press("Escape")
  await expect(chat).toHaveValue("swift:7b")

  await row.getByRole("button", { name: "Change" }).click()
  await expect(row.getByLabel("Context length")).toHaveValue("32768")
  await row.getByLabel("Name").fill("The rack")
  await row.getByRole("button", { name: "Save" }).click()
  const renamed = page.getByRole("group", { name: "The rack" })
  await expect(renamed.getByText("Connected")).toBeVisible()
  await expect(chat).toHaveValue("swift:7b")
  await renamed.getByRole("button", { name: "Disconnect" }).click()
  await renamed.getByRole("button", { name: "Disconnect The rack" }).click()
  await expect(page.getByText("Connect a provider first")).toBeVisible()
  server.close()
})

test("a letter waits while a compatible provider is connected beside it", async ({ page }) => {
  const { server, load } = computer()
  load()
  await new Promise<void>((done) => {
    server.listen(0, "127.0.0.1", done)
  })
  // It does not arrive: the tests after this one begin with nobody there.
  const letters: unknown[] = []
  await page.route("**/letterati.v1.AgentService/WriteFirstLetter", (route) => {
    letters.push(route.request().postDataJSON())
    return route.abort()
  })
  await page.goto("/")
  await page.getByLabel("Its name").fill("Ferney")
  await page.getByRole("textbox", { name: "Letter" }).fill("Hello.")
  await page.getByRole("button", { name: "Send" }).click()
  await expect(page.getByText("Connect a model first")).toBeVisible()

  await page.getByRole("button", { name: "OpenAI-compatible API" }).click()
  await expect(page.getByLabel("Name", { exact: true })).toBeFocused()
  await page.getByLabel("Name", { exact: true }).fill("My computer")
  const { port } = server.address() as AddressInfo
  await page.getByLabel("API address").fill(`http://127.0.0.1:${port}/v1`)
  await page.getByRole("button", { name: "Connect", exact: true }).click()

  const model = page.getByRole("combobox", { name: "Model" })
  await expect(model).toBeFocused()
  await model.fill("mute:2b")
  await model.press("Enter")
  await expect(page.getByText("This model did not call a tool")).toBeVisible()
  expect(letters).toEqual([])
  await model.fill("swift:7b")
  await model.press("Enter")
  await expect
    .poll(() => letters)
    .toEqual([expect.objectContaining({ letter: { to: "Ferney", text: "Hello." } })])

  await page.goto("/admin/models")
  const row = page.getByRole("group", { name: "My computer" })
  await row.getByRole("button", { name: "Disconnect" }).click()
  await row.getByRole("button", { name: "Disconnect My computer" }).click()
  await expect(page.getByText("Connect a provider first")).toBeVisible()
  await page.evaluate(() => localStorage.removeItem("letterati.letters"))
  server.close()
})

test("what searches the web is chosen among the models that can", async ({ page }) => {
  await page.goto("/admin/models")
  const connect = async (name: string) => {
    const row = page.getByRole("group", { name, exact: true })
    await row.getByRole("button", { name: "Connect" }).click()
    await row.getByLabel("API key").fill("good")
    await row.getByLabel("API address").fill(url)
    await row.getByRole("button", { name: "Connect" }).click()
    await expect(row.getByText("Connected")).toBeVisible()
  }
  await connect("Anthropic")
  await expect(page.getByText("No connected provider can search the web")).toBeVisible()
  await connect("OpenAI")
  const search = page.getByRole("combobox", { name: "Search" })
  await expect(search).toHaveValue("Each agent’s own model")
  await expect(page.getByText("Each search is one more call to a model")).toBeVisible()
  await search.click()
  // Those of the other provider cannot, and are not there to choose.
  await expect(page.getByRole("option")).toHaveText([
    "Each agent’s own model",
    "swift-1",
    "swift-2",
  ])
  await page.getByRole("option", { name: "swift-2" }).click()
  await expect(search).toHaveValue("swift-2")
  await page.reload()
  await expect(search).toHaveValue("swift-2")
  await search.click()
  await page.getByRole("option", { name: "Each agent’s own model" }).click()
  await expect(search).toHaveValue("Each agent’s own model")
  await page.reload()
  await expect(search).toHaveValue("Each agent’s own model")

  const disconnect = async (name: string) => {
    const row = page.getByRole("group", { name, exact: true })
    await row.getByRole("button", { name: "Disconnect" }).click()
    await row.getByRole("button", { name: `Disconnect ${name}` }).click()
    await expect(row.getByRole("button", { name: "Connect" })).toBeVisible()
  }
  await disconnect("Anthropic")
  await disconnect("OpenAI")
  await expect(page.getByText("Connect a provider first")).toBeVisible()
})

test("ChatGPT is authorized on its own page, or with the address pasted", async ({
  page,
  context,
}) => {
  await context.route("https://auth.openai.com/**", (route) => route.fulfill({ body: "ChatGPT" }))
  await page.goto("/admin/models")
  const row = page.getByRole("group", { name: "ChatGPT" })
  await row.getByRole("button", { name: "Connect" }).click()
  await expect(row.getByText("in the background")).toBeVisible()
  const opened = context.waitForEvent("page")
  await row.getByRole("link", { name: "Authorize in ChatGPT" }).click()
  const asked = new URL((await opened).url()).searchParams

  const address = row.getByRole("textbox")
  await address.fill("https://chatgpt.com/")
  await row.getByRole("button", { name: "Finish" }).click()
  await expect(row.getByText("This is not the address of that page")).toBeVisible()

  const back = `${asked.get("redirect_uri")}?state=${asked.get("state")}&error=access_denied`
  await address.fill(back)
  await row.getByRole("button", { name: "Finish" }).click()
  await expect(row.getByText("it was not approved")).toBeVisible()
  await row.getByRole("button", { name: "Finish" }).click()
  await expect(row.getByText("expired or was already used")).toBeVisible()
})
