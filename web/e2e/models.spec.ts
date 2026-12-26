import { createServer } from "node:http"
import type { AddressInfo } from "node:net"

import { expect, test } from "@playwright/test"

import { modelsFor } from "./admin"
import { computer } from "./computer"

// There is one set of lists in the core. What a compatible provider had in them goes with
// it, so those come first and leave them empty. The others leave models behind that are
// not connected.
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

test("a compatible provider is given by its address, and its model by its name", async ({
  page,
}) => {
  const { url: at, load, close } = await computer()
  await page.goto("/admin/providers")
  const add = page.getByRole("group", { name: "OpenAI-compatible API" })
  await add.getByRole("button", { name: "Connect" }).click()
  const name = "Provider name"
  await expect(add.getByLabel(name)).toBeFocused()
  await add.getByLabel("API address").fill("localhost:11434")
  await add.getByRole("button", { name: "Connect" }).click()
  await expect(add.getByText("Give it a name")).toBeVisible()
  await expect(add.getByLabel("Context length")).toHaveCount(0)
  await add.getByLabel(name).fill("My computer")
  await add.getByRole("button", { name: "Connect" }).click()
  await expect(add.getByText("This has to be a full address")).toBeVisible()
  await add.getByLabel("API address").fill(at)
  await add.getByRole("button", { name: "Connect" }).click()
  const row = page.getByRole("group", { name: "My computer" })
  await expect(row.getByText(at)).toBeVisible()

  // Nothing is chosen by itself, and one that calls no tools is not chosen.
  await expect(row.getByText("Not used")).toBeVisible()
  await page.goto("/admin/models")
  const { rows, adder: chat } = modelsFor(page, "Conversations")
  await expect(rows).toHaveCount(0)
  await expect(page.getByText("My computer has no list of its models")).toBeVisible()
  await chat.fill("mute:2b")
  await page.getByRole("option", { name: "mute:2b" }).click()
  await expect(page.getByText("This model did not call a tool")).toBeVisible()
  await expect(rows).toHaveCount(0)
  await chat.fill("swift:7b")
  await chat.press("Enter")
  await expect(page.getByText("Trying whether swift:7b can call tools")).toBeVisible()
  load()
  await expect(page.getByText("Trying whether")).toBeHidden()
  await expect(rows).toHaveText([/swift:7bMy computer/])
  await page.reload()
  await expect(rows).toHaveText([/swift:7bMy computer/])

  // Another name may be given up again.
  await chat.fill("mute:2b")
  await expect(page.getByRole("option")).toHaveText(["mute:2b"])
  await chat.press("Escape")
  await expect(chat).toHaveValue("")

  await page.goto("/admin/providers")
  await row.getByRole("button", { name: "Change" }).click()
  await row.getByLabel(name).fill("The rack")
  await row.getByRole("button", { name: "Save" }).click()
  const renamed = page.getByRole("group", { name: "The rack" })
  await expect(renamed.getByText("Connected")).toBeVisible()
  await expect(renamed.getByText("Used for: Conversations")).toBeVisible()
  await renamed.getByRole("button", { name: "Disconnect" }).click()
  await renamed.getByRole("button", { name: "Disconnect The rack" }).click()
  await expect(renamed).toHaveCount(0)
  close()
})

test("how much a model takes is for the user to say where its provider does not", async ({
  page,
}) => {
  const { url: at, close } = await computer([
    { id: "plain" },
    { id: "long", context_length: 1_000_000 },
    { id: "tiny", max_model_len: 8_192 },
  ])
  await page.goto("/admin/providers")
  const add = page.getByRole("group", { name: "OpenAI-compatible API" })
  await add.getByRole("button", { name: "Connect" }).click()
  await add.getByLabel("Provider name").fill("The rack")
  await add.getByLabel("API address").fill(at)
  await add.getByRole("button", { name: "Connect" }).click()
  await expect(page.getByRole("group", { name: "The rack" })).toBeVisible()

  // Only those in use are asked about.
  const row = page.getByRole("group", { name: "The rack" })
  const { rows, adder, press } = modelsFor(page, "Conversations")
  const length = row.getByLabel("Context length")
  /** Has this one alone to talk with, and goes back to its provider. */
  const choose = async (model: string, before?: string) => {
    await page.goto("/admin/models")
    await adder.fill(model)
    await page.getByRole("option", { name: model }).click()
    await expect(rows.last()).toContainText(model)
    if (before) {
      await press(`Remove ${before}`).click()
      await expect(rows).toHaveCount(1)
    }
    await page.goto("/admin/providers")
  }
  /** Does something that has the length kept, and waits until it is. */
  const keeps = async (act: () => Promise<void>) => {
    const kept = page.waitForResponse("**/letterati.v1.ModelService/SetModelLength")
    await act()
    expect((await kept).ok()).toBe(true)
  }
  await expect(length).toHaveCount(0)
  await choose("plain")
  await expect(length).toHaveValue("")
  await expect(length).not.toHaveAttribute("placeholder")
  await expect(length).toHaveAccessibleName("Context length plain")
  await expect(row.getByText("Left empty, agents write a summary at 100,000")).toBeVisible()
  await length.fill("8,192")
  await length.press("Enter")
  await expect(page.getByText("There has to be room for a conversation")).toBeVisible()
  await length.fill("65,536")
  await expect(page.getByText("There has to be room for a conversation")).toBeHidden()
  await keeps(() => length.press("Enter"))
  await page.reload()
  await expect(length).toHaveValue("65536")

  // Each model has its own, and one that takes too little is not chosen.
  await choose("long", "plain")
  await expect(length).toHaveAttribute("placeholder", "1,000,000")
  await expect(length).toHaveValue("")
  await expect(length).toHaveAccessibleName("Context length long")
  await length.fill("200000")
  await keeps(() => length.blur())
  await page.goto("/admin/models")
  await adder.fill("tiny")
  await page.getByRole("option", { name: "tiny" }).click()
  await expect(page.getByText("The rack says this model takes fewer than 32,000")).toBeVisible()
  await page.reload()
  await expect(rows).toHaveText([/long/])
  await page.goto("/admin/providers")
  await expect(length).toHaveValue("200000")
  await length.fill("")
  await keeps(() => length.blur())
  await page.reload()
  await expect(length).toHaveAttribute("placeholder", "1,000,000")
  await expect(length).toHaveValue("")
  await choose("plain", "long")
  await expect(length).toHaveValue("65536")

  await row.getByRole("button", { name: "Disconnect" }).click()
  await row.getByRole("button", { name: "Disconnect The rack" }).click()
  await expect(row).toHaveCount(0)
  await expect(length).toHaveCount(0)
  close()
})

test("a letter waits while a compatible provider is connected beside it", async ({ page }) => {
  const { url: at, load, close } = await computer()
  load()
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
  await expect(page.getByLabel("Provider name")).toBeFocused()
  await page.getByLabel("Provider name").fill("My computer")
  await page.getByLabel("API address").fill(at)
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

  await page.goto("/admin/providers")
  const row = page.getByRole("group", { name: "My computer" })
  await expect(row.getByText("Used for: Conversations")).toBeVisible()
  await row.getByRole("button", { name: "Disconnect" }).click()
  await row.getByRole("button", { name: "Disconnect My computer" }).click()
  await expect(row).toHaveCount(0)
  await page.evaluate(() => localStorage.removeItem("letterati.letters"))
  close()
})

test("an API key is checked, gives a model to choose from, and can be removed", async ({
  page,
}) => {
  await page.goto("/admin/models")
  await page.getByRole("link", { name: "Connect a provider first" }).click()
  await expect(page).toHaveURL("/admin/providers")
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
  await expect(row.getByText("API key, billed by use")).toBeVisible()
  await expect(row.getByText("Used for: Conversations, Voice to text")).toBeVisible()

  // The first one it suggests is there to talk with. Another comes behind it, and takes
  // its place once that is taken out.
  await page.goto("/admin/models")
  const { rows, adder, press, add } = modelsFor(page, "Conversations")
  await expect(rows).toHaveText([/swift/])
  await adder.click()
  await expect(page.getByRole("option")).toHaveText(["swift-2"])
  await page.keyboard.press("Escape")
  await add("swift-2")
  await expect(adder).toHaveValue("")
  await press("Remove swift-1").click()
  await expect(rows).toHaveText([/swift-2OpenAI/])
  // Without any there would be nobody to talk with.
  await expect(press("Remove swift-2")).toHaveCount(0)
  await page.reload()
  await expect(rows).toHaveText([/swift-2OpenAI/])

  await page.goto("/admin/providers")
  await row.getByRole("button", { name: "Disconnect" }).click()
  await expect(
    row.getByText("its models are passed over for: Conversations, Voice to text."),
  ).toBeVisible()
  await expect(row.getByText("No connected default model to talk with is left.")).toBeVisible()
  await row.getByRole("button", { name: "Keep it" }).click()
  await row.getByRole("button", { name: "Disconnect" }).click()
  await row.getByRole("button", { name: "Disconnect OpenAI" }).click()
  await expect(row.getByRole("button", { name: "Connect" })).toBeVisible()
  await page.goto("/admin/models")
  await expect(page.getByText("Connect a provider first")).toBeVisible()
  await expect(rows).toHaveText([/swift-2OpenAINot connected/])
  await expect(adder).toHaveCount(0)
})

test("what searches the web is chosen among the models that can", async ({ page }) => {
  await page.goto("/admin/providers")
  const connect = async (name: string) => {
    const row = page.getByRole("group", { name, exact: true })
    await row.getByRole("button", { name: "Connect" }).click()
    await row.getByLabel("API key").fill("good")
    await row.getByLabel("API address").fill(url)
    await row.getByRole("button", { name: "Connect" }).click()
    await expect(row.getByText("Connected")).toBeVisible()
  }
  await connect("Anthropic")
  await page.goto("/admin/models")
  await expect(page.getByText("No connected provider can search the web")).toBeVisible()
  await page.goto("/admin/providers")
  await connect("OpenAI")
  await page.goto("/admin/models")
  const { list, rows, adder, add, press } = modelsFor(page, "Web search")
  await expect(rows).toHaveCount(0)
  await expect(list.getByText("Agents search with the first model they talk with")).toBeVisible()
  await adder.click()
  // Those of the other provider cannot, and are not there to choose.
  await expect(page.getByRole("option")).toHaveText(["swift-1", "swift-2"])
  await page.keyboard.press("Escape")
  await add("swift-2")
  await expect(list.getByText("Each search is one more call to a model")).toBeVisible()
  await add("swift-1")
  await page.reload()
  await expect(rows).toHaveText([/swift-2OpenAI/, /swift-1OpenAI/])
  await press("Remove swift-2").click()
  await press("Remove swift-1").click()
  await expect(rows).toHaveCount(0)
  await expect(list.getByText("Agents search with the first model they talk with")).toBeVisible()

  await page.goto("/admin/providers")
  const disconnect = async (name: string) => {
    const row = page.getByRole("group", { name, exact: true })
    await row.getByRole("button", { name: "Disconnect" }).click()
    await row.getByRole("button", { name: `Disconnect ${name}` }).click()
    await expect(row.getByRole("button", { name: "Connect" })).toBeVisible()
  }
  await disconnect("Anthropic")
  await disconnect("OpenAI")
})

test("ChatGPT is authorized on its own page, or with the address pasted", async ({
  page,
  context,
}) => {
  await context.route("https://auth.openai.com/**", (route) => route.fulfill({ body: "ChatGPT" }))
  await page.goto("/admin/providers")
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
