import { expect, type Page, test } from "@playwright/test"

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

test("the user and the agent put emoji on a message, which every page sees", async ({
  page,
  context,
}) => {
  const provider = await connected(page)
  const other = await context.newPage()
  await other.goto("/")
  const row = (p: Page) => log(p).locator("[data-event]", { hasText: "The moon is up." })
  const of = (p: Page, name: string) => row(p).getByRole("group", { name })

  provider.will({ calls: [["say", { text: "I see it." }]] })
  await box(page).fill("The moon is up.")
  await box(page).press("Enter")
  await expect(log(page).getByText("I see it.")).toBeVisible()
  await row(page).hover()
  await row(page).getByRole("button", { name: "React", exact: true }).click()
  await page.getByRole("searchbox", { name: "Search emoji" }).fill("party popper")
  await page.keyboard.press("Enter")
  await expect(page.getByRole("dialog")).toBeHidden()
  await expect(of(page, "Your reactions")).toHaveText(/🎉/)
  await expect(of(other, "Your reactions")).toHaveText(/🎉/)

  // It knows the message by the number that stands over it.
  const [, number] = /#(\d+)[^#]*The moon is up\./.exec(provider.shown())!
  provider.will({ calls: [["react", { message: Number(number), emoji: "🌕" }]] })
  await box(page).fill("Did you see how round it is?")
  await box(page).press("Enter")
  await expect(of(page, "Ferney’s reactions")).toHaveText(/🌕/)
  await expect(of(other, "Ferney’s reactions")).toHaveText(/🌕/)

  await of(other, "Your reactions").getByRole("button", { name: "Remove 🎉" }).click()
  await expect(of(page, "Your reactions")).toHaveCount(0)
  await page.reload()
  await expect(of(page, "Ferney’s reactions")).toHaveText(/🌕/)
  await expect(of(page, "Your reactions")).toHaveCount(0)
  provider.close()
})
