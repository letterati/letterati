import { createServer } from "node:http"
import type { AddressInfo } from "node:net"

import { expect, test } from "@playwright/test"

import { modelsFor } from "./admin"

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
        ? { data: [{ id: "swift-1", context_length: 200_000 }, { id: "swift-2" }] }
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
  const { rows, adder, press } = modelsFor(page)
  await expect(rows).toHaveText([/swift/])
  await adder.click()
  await expect(page.getByRole("option")).toHaveText(["swift-2"])
  await page.keyboard.press("Escape")
  // Nobody says how much that one takes, so the user has to.
  await adder.fill("swift-2")
  await page.getByRole("option", { name: "swift-2", exact: true }).click()
  await expect(
    page.getByText("The context length of swift-2 could not be found out."),
  ).toBeVisible()
  await expect(rows).toHaveText([/swift/])
  await page.getByRole("button", { name: "Use it anyway" }).click()
  await expect(rows).toHaveCount(2)
  await expect(adder).toHaveValue("")
  // It is asked about first, in its own line.
  await press("Remove swift-1").click()
  await press("Keep it").click()
  await expect(rows).toHaveCount(2)
  await press("Remove swift-1").click()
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
