import { randomUUID } from "node:crypto"

import { expect, type Page, test } from "@playwright/test"

import { visit } from "./front"
import { openRouter } from "./openrouter"

// The agent is the one the first letter woke, and has said its first words.
// It waits three seconds after a message in case there is another.
test.describe.configure({ mode: "serial" })

const call = async (page: Page, method: string, data: object) => {
  const res = await page.request.post(`/rpc/letterati.v1.${method}`, {
    data,
    headers: { origin: new URL(page.url()).origin },
  })
  expect(res.status(), await res.text()).toBe(200)
  return res.json()
}

async function connected(page: Page) {
  const provider = await openRouter()
  await page.goto("/")
  await expect(page.getByRole("textbox")).toBeVisible()
  await call(page, "ModelService/Connect", {
    provider: "openrouter",
    key: "sk-or-v1-test",
    baseUrl: provider.url,
  })
  return provider
}

const box = (page: Page) => page.getByRole("textbox")
const log = (page: Page) => page.getByRole("log")

test("two pages talk with the agent, which may also say nothing", async ({ page, context }) => {
  const provider = await connected(page)
  const other = await context.newPage()
  await other.goto("/")
  await expect(other.getByText("Chose this colour for itself")).toBeVisible()

  const thought = Promise.withResolvers<void>()
  provider.will({ calls: [["say", { text: "It stopped an hour ago." }]], after: thought.promise })
  await box(page).fill("Does it still rain?")
  await box(page).press("Enter")
  await expect(box(page)).toHaveValue("")
  const both = (look: (p: Page) => Promise<void>) => Promise.all([look(page), look(other)])
  await both(async (p) => {
    // The first words and the letter are in the conversation now.
    await expect(log(p).getByText("Does it still rain?")).toBeVisible()
    await expect(log(p).getByText("Thank you for the rain.")).toBeVisible()
    await expect(log(p).getByText("Stay as long as you like. F.")).toBeVisible()
    await expect(p.getByText("Ferney is writing")).toBeVisible()
  })
  thought.resolve()
  await both(async (p) => {
    await expect(log(p).getByText("It stopped an hour ago.")).toBeVisible()
    await expect(p.getByText("Ferney is writing")).toBeHidden()
  })

  // Shift and Enter starts another line.
  const silent = Promise.withResolvers<void>()
  provider.will({ calls: [], after: silent.promise })
  await box(other).fill("Good.")
  await box(other).press("Shift+Enter")
  await box(other).pressSequentially("Never mind.")
  await box(other).press("Enter")
  await expect(log(page).getByText("Good.\nNever mind.")).toBeVisible()
  await expect(page.getByText("Ferney is writing")).toBeVisible()
  silent.resolve()
  await expect(page.getByText("Ferney is writing")).toBeHidden()
  await expect(log(page).getByRole("article")).toHaveCount(
    await log(other).getByRole("article").count(),
  )
  provider.close()
})

test("what an agent writes in Markdown is set, and what the user writes stays", async ({
  page,
}) => {
  const provider = await connected(page)
  provider.will({
    calls: [
      [
        "say",
        {
          text: "Two **things** came.\nThe second is `late`.\n\n- a letter\n- a map\n\n| Post | Days |\n|---|--:|\n| Geneva | 3 |\n\n```sh\nls letters\n```\n\n![A map](https://example.org/map.png)",
        },
      ],
    ],
  })
  await box(page).fill("What came with the **post**?")
  await box(page).press("Enter")
  await expect(log(page).getByText("What came with the **post**?")).toBeVisible()
  const said = log(page).getByRole("article").filter({ hasText: "came." }).last()
  await expect(said.locator("strong")).toHaveText("things")
  await expect(said.getByRole("listitem")).toHaveText(["a letter", "a map"])
  await expect(said.getByRole("cell", { name: "Geneva" })).toBeVisible()
  await expect(said.getByText("ls letters")).toBeVisible()
  // The line break is seen.
  await expect(said.locator("p").first()).toHaveText("Two things came.\nThe second is late.", {
    useInnerText: true,
  })
  // Loading it would tell its host who reads this.
  await expect(said.getByRole("img", { name: "A map" })).toHaveCount(0)
  await expect(said.getByRole("link", { name: "A map" })).toBeVisible()
  provider.close()
})

test("while the agent searches the web, the page says so", async ({ page }) => {
  const provider = await connected(page)
  const found = Promise.withResolvers<void>()
  provider.will(
    { calls: [["web_search", { question: "Does the ferry run on 24 December?" }]] },
    { found: "It runs until noon.", at: "https://example.org/ferry", after: found.promise },
    { calls: [["say", { text: "Until noon." }]] },
  )
  await box(page).fill("Does the ferry run?")
  await box(page).press("Enter")
  await expect(page.getByText("Ferney is searching the web")).toBeVisible()
  found.resolve()
  await expect(log(page).getByText("Until noon.")).toBeVisible()
  await expect(page.getByText("Ferney is searching the web")).toBeHidden()
  await expect.poll(provider.shown).toContain("It runs until noon.")
  expect(provider.shown()).toContain("1. A page https://example.org/ferry")
  provider.close()
})

test("what the core did not hear is kept, and sent again once", async ({ page }) => {
  const provider = await connected(page)
  await page.route(/ConversationService\/Say$/, (route) => route.abort())
  await box(page).fill("Are you there?")
  await page.getByRole("button", { name: "Send" }).click()
  await expect(page.getByText("Not delivered")).toBeVisible()
  await page.reload()
  await expect(page.getByText("Not delivered")).toBeVisible()

  provider.will({ calls: [["say", { text: "Still here." }]] })
  // The core hears it, but its answer gets lost.
  await page.unroute(/ConversationService\/Say$/)
  await page.route(/ConversationService\/Say$/, async (route) => {
    await route.fetch()
    await route.abort()
  })
  await page.getByRole("button", { name: "Send again" }).click()
  await expect(log(page).getByText("Still here.")).toBeVisible()
  await expect(page.getByText("Not delivered")).toBeHidden()
  await expect(log(page).getByText("Are you there?")).toHaveCount(1)
  await page.reload()
  await expect(log(page).getByText("Are you there?")).toHaveCount(1)
  provider.close()
})

test("it says why it cannot go on, and goes on as soon as it can", async ({ page }) => {
  const provider = await connected(page)
  provider.will({ status: 402, message: "Insufficient credits" })
  await box(page).fill("And now?")
  await box(page).press("Enter")
  await expect(page.getByText("The quota at OpenRouter is used up.")).toBeVisible()
  provider.will(
    { status: 402, message: "Insufficient credits, still" },
    { calls: [["say", { text: "Now I can." }]] },
  )
  await page.getByRole("button", { name: "Try again" }).click()
  await expect(page.getByText("Insufficient credits, still")).toBeVisible()
  // Another model may help, and nobody has to say so.
  await call(page, "ModelService/SetModels", {
    usage: "chat",
    list: { models: [{ provider: "openrouter", model: "birds/swift-2" }] },
  })
  await expect(log(page).getByText("Now I can.")).toBeVisible()
  await expect(page.getByText("Insufficient credits, still")).toBeHidden()
  provider.close()
})

test("a long conversation is read from its end", async ({ page }) => {
  const provider = await connected(page)
  const { agents } = await page.evaluate(async () => {
    // One message of a stream: five bytes, and then JSON.
    const res = await fetch("/rpc/letterati.v1.SystemService/Watch", {
      method: "POST",
      headers: { "content-type": "application/connect+json" },
      body: new Uint8Array([0, 0, 0, 0, 2, 123, 125]),
    })
    const { value } = await res.body!.getReader().read()
    return JSON.parse(new TextDecoder().decode(value!.slice(5))) as {
      agents: { mainConversationId: string }[]
    }
  })
  const conversationId = agents[0]!.mainConversationId
  for (let i = 1; i <= 70; i++)
    // oxlint-disable-next-line no-await-in-loop -- in this order
    await call(page, "ConversationService/Say", {
      conversationId,
      id: randomUUID(),
      text: `No. ${i}.`,
    })
  await page.reload()
  await expect(log(page).getByText("No. 70.")).toBeInViewport()
  await expect(log(page).getByText("No. 10.", { exact: true })).toHaveCount(0)

  const first = log(page).getByText("No. 11.", { exact: true })
  await first.scrollIntoViewIfNeeded()
  await expect(log(page).getByText("Thank you for the rain.")).toBeAttached()
  // What one was reading stays where it was.
  await expect(first).toBeInViewport()
  await page.getByRole("button", { name: "Latest" }).click()
  await expect(log(page).getByText("No. 70.")).toBeInViewport()
  provider.close()
})

test("one stops the agent, which goes on with the next word", async ({ page }) => {
  const provider = await connected(page)
  const stop = page.getByRole("button", { name: "Stop", exact: true })
  const never = Promise.withResolvers<void>()
  provider.will({ calls: [["say", { text: "Too late." }]], after: never.promise })
  await box(page).fill("Count all the stars.")
  await box(page).press("Enter")
  await expect(page.locator("form").getByText("Ferney is writing")).toBeVisible()
  await stop.click()
  await expect(log(page).getByText("You stopped Ferney")).toBeVisible()
  await expect(stop).toBeHidden()
  never.resolve()

  provider.will({ calls: [["say", { text: "One star, then." }]] })
  await box(page).fill("One is enough.")
  await box(page).press("Enter")
  await expect(log(page).getByText("One star, then.")).toBeVisible()
  await expect(log(page).getByText("Too late.")).toHaveCount(0)
  provider.close()
})

test("one pauses the only agent, and has it go on", async ({ page }) => {
  const provider = await connected(page)
  const main = page.getByRole("main")
  const button = (name: string) => page.getByRole("button", { name, exact: true })
  const side = page.getByRole("navigation", { name: "Main" })

  await visit(page, "Ferney")
  await button("Pause").click()
  await expect(main.getByText("Ferney stops whatever it is doing at once")).toBeVisible()
  await button("Not now").click()
  await expect(main.getByText("Nothing wakes Ferney")).toBeVisible()
  await button("Pause").click()
  await button("Pause").click()
  await expect(main.getByText("Ferney is paused, since")).toBeVisible()

  // Its conversation is still where the way in leads, only that one cannot write.
  await page.goto("/")
  await expect(page).toHaveURL(/\/agents\/[0-9a-f-]{36}$/)
  await expect(log(page).getByText("You paused Ferney")).toBeVisible()
  await expect(button("Resume")).toBeVisible()
  await expect(box(page)).toHaveCount(0)
  await expect(side.getByRole("link", { name: "Ferney" })).toContainText("Paused")
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto("/")
  await side.getByRole("link", { name: "New agent" }).click()
  await page.getByLabel("Its name").fill("Voltaire")
  await page.getByRole("link", { name: "Back" }).click()
  await side.getByRole("link", { name: "New agent" }).click()
  await expect(page.getByLabel("Its name")).toHaveValue("Voltaire")
  await page.setViewportSize({ width: 1280, height: 720 })

  // It came with a machine of its own, which rests with it.
  await page.goto("/admin/spaces")
  await main.getByRole("link", { name: "Ferney" }).click()
  const state = page.getByRole("region", { name: "State" })
  await expect(state).toContainText("It is stopped while Ferney is paused")
  await expect(state.getByRole("button")).toHaveCount(0)

  provider.will({ calls: [["say", { text: "Here I am." }]] })
  await page.getByRole("link", { name: "Back to chat" }).click()
  await button("Resume").click()
  await expect(log(page).getByText("You resumed Ferney")).toBeVisible()
  await expect(log(page).getByText("Here I am.")).toBeVisible()
  await expect(box(page)).toBeVisible()
  await expect(side.getByRole("link", { name: "Ferney" })).not.toContainText("Paused")
  provider.close()
})
