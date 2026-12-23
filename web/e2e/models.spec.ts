import { createServer } from "node:http"
import type { AddressInfo } from "node:net"

import { expect, test } from "@playwright/test"

// Both devices share one core, and there is one choice of model in it.
test.skip(({ isMobile }) => isMobile)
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
  const row = page.getByRole("group", { name: "OpenAI" })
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
