import { expect, type Page, test } from "@playwright/test"

import { administer, giveModel, modelsFor } from "./admin"
import { connected, openRouter } from "./openrouter"

// There is one set of lists in the core, and Ferney and Voltaire are there.

const conversation = (page: Page) => page.getByRole("log")
const quiet = (page: Page) => page.getByText(/ can’t be used \(/)

/** Another server, with models of its own. Before one of them is taken into a list it
 * is asked to call a tool. */
async function nest(page: Page) {
  const server = await openRouter(["wren-1", "wren-2"])
  await page.goto("/admin/providers")
  const form = page.getByRole("group", { name: "OpenAI-compatible API" })
  await form.getByRole("button", { name: "Connect" }).click()
  await form.getByLabel("Provider name").fill("The nest")
  await form.getByLabel("API address").fill(`${server.url}/v1`)
  await form.getByRole("button", { name: "Connect" }).click()
  await expect(page.getByRole("group", { name: "The nest" })).toBeVisible()
  return server
}
const tried = { calls: [["ready", {}]] as [string, object][] }

async function write(page: Page, text: string) {
  await page.goto("/")
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await page.getByRole("textbox").fill(text)
  await page.getByRole("textbox").press("Enter")
}

test("the next one answers when the key is refused, and one line says so", async ({ page }) => {
  const first = await connected(page)
  const other = await nest(page)
  await giveModel(page, "Ferney")
  await page.goto("/admin/models")
  other.will(tried)
  await modelsFor(page).add("wren-2")
  first.will({ status: 401, message: "This key was revoked" })
  other.will({ calls: [["say", { text: "Wrens are small." }]] })
  await write(page, "What are wrens?")
  await expect(conversation(page).getByText("Wrens are small.")).toBeVisible()
  const line = conversation(page).getByText(
    "swift-1 can’t be used (Access refused). wren-2 answers instead.",
  )
  await expect(line).toBeVisible()
  await expect(quiet(page)).toHaveCount(1)
  await expect(page.getByRole("button", { name: "Try again" })).toHaveCount(0)
  // It is not said again.
  other.will({ calls: [["say", { text: "And brown." }]] })
  await write(page, "And what else?")
  await expect(conversation(page).getByText("And brown.")).toBeVisible()
  await page.reload()
  await expect(conversation(page).getByText("And brown.")).toBeVisible()
  await expect(quiet(page)).toHaveCount(1)

  await page.goto("/admin/models")
  const { rows } = modelsFor(page)
  await expect(rows).toHaveText([/Access refused, not asked again until/, /In use now/])
  await page.goto("/admin/providers")
  const service = page.getByRole("group", { name: "OpenRouter" })
  await expect(service.getByText(/^Access refused, not asked again until/)).toBeVisible()

  await administer(page, "Ferney")
  await page.getByRole("link", { name: "Timeline" }).click()
  const wake = page.getByRole("main").getByRole("region").first()
  await expect(wake.getByText("The nest · birds/wren-2").first()).toBeVisible()
  await expect(
    wake.getByText("instead of OpenRouter · birds/swift-1 (Access refused)").first(),
  ).toBeVisible()

  // With another key it is asked first again. What happened stays where it did.
  first.close()
  const again = await connected(page)
  again.will({ calls: [["say", { text: "I am back." }]] })
  await write(page, "And you?")
  await expect(conversation(page).getByText("I am back.")).toBeVisible()
  await expect(quiet(page)).toHaveCount(1)
  again.close()

  // The tests that follow know of one provider.
  await page.goto("/admin/providers")
  const row = page.getByRole("group", { name: "The nest" })
  await row.getByRole("button", { name: "Disconnect" }).click()
  await row.getByRole("button", { name: "Disconnect The nest" }).click()
  await expect(row).toHaveCount(0)
  other.close()
})
