import { expect, type Page, test } from "@playwright/test"

import { giveModel } from "./admin"
import { connected, type Step } from "./openrouter"
import { telegram } from "./telegram"

// Ferney and Voltaire are there, and nobody is connected to Telegram. Bots, tokens and
// Mira are made up.
const mira = { id: 21, name: "Mira", user: "mira_21" }
const tokens = { Ferney: "345678:made-up-for-this-test", Voltaire: "456789:made-up-for-this-test" }
/** The row of an agent, which also says what is unread. */
const row = (page: Page, name: string) =>
  page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: new RegExp(`^${name}`) })
const said = (page: Page, text: string) =>
  page.getByRole("log").getByRole("article").filter({ hasText: text })
const say = (text: string, whisper = false): Step => ({ calls: [["say", { text, whisper }]] })

test("agents in a group speak once the user lets them, and each hears only its own whispers", async ({
  page,
}) => {
  test.setTimeout(90_000)
  const provider = await connected(page)
  await giveModel(page, "Ferney", "swift-1")
  await giveModel(page, "Voltaire", "swift-2")
  const ferney = (...steps: Step[]) => provider.willAs("birds/swift-1", ...steps)
  const voltaire = (...steps: Step[]) => provider.willAs("birds/swift-2", ...steps)
  const first = await telegram(tokens.Ferney, { id: 345678, name: "F", user: "ferney_g_bot" })
  const second = first.add(tokens.Voltaire, { id: 456789, name: "V", user: "voltaire_g_bot" })

  const headers = { origin: new URL(page.url()).origin }
  const call = async (method: string, data: object) => {
    const res = await page.request.post(`/rpc/letterati.v1.IMService/${method}`, { data, headers })
    expect(res.status(), await res.text()).toBe(200)
    return (await res.json()) as { url?: string }
  }
  await page.goto("/")
  const agents: string[] = []
  for (const [name, bot] of [
    ["Ferney", first],
    ["Voltaire", second],
  ] as const) {
    /* oxlint-disable no-await-in-loop -- one after another */
    const agentId = (await row(page, name).getAttribute("href"))!.split("/").at(-1)!
    agents.push(agentId)
    await call("ConnectTelegram", { agentId, token: tokens[name] })
    const { url } = await call("CreateIMLink", { agentId, platform: "telegram" })
    bot.write(`/start ${new URL(url!).searchParams.get("start")}`)
    await expect.poll(() => bot.sent.join()).toContain(`Paired with ${name}`)
    /* oxlint-enable no-await-in-loop */
  }
  const paired = second.sent.length

  // The user brings them in. The way there is in the conversation with the agent, and
  // Letterati says so where the user is.
  const speaks = first.group({ id: -1001, title: "Garden" }, Object.values(tokens))
  await expect.poll(() => first.sent.at(-1)).toContain("under Ferney → Contacts")
  await expect.poll(() => second.sent.length).toBe(paired + 1)
  speaks(mira, "@ferney_g_bot, what grows in the shade?")
  await page.goto("/")
  await row(page, "Ferney").click()
  const log = page.getByRole("log")
  await expect(log.getByText(/^Ferney was invited to the group “Garden” and waits/)).toBeVisible()
  await log.getByRole("link", { name: "View the group “Garden”" }).click()
  await expect(said(page, "what grows in the shade?")).toBeVisible()
  await expect(page.getByRole("textbox")).toHaveCount(0)
  await page.getByRole("button", { name: "Approve" }).click()
  const box = page.getByRole("textbox")
  await expect(box).toBeVisible()
  expect(first.sent).toHaveLength(paired + 1)

  ferney(say("Ferns do."))
  speaks(mira, "And now, @ferney_g_bot?")
  await expect(said(page, "Ferns do.")).toBeVisible()
  await expect.poll(() => first.sent.at(-1)).toBe("Ferns do.")

  // The other one is let in as well, and the user whispers to that one alone.
  const group = page.url()
  await page.goto(`/agents/${agents[1]}/contacts`)
  await page
    .getByRole("region", { name: "Groups" })
    .getByRole("link", { name: /Garden/ })
    .click()
  await page.getByRole("button", { name: "Approve" }).click()
  await expect(box).toBeVisible()
  await page.goto(group)
  voltaire(say("Only between us.", true))
  await box.pressSequentially("@Volt")
  await box.press("Enter")
  await box.pressSequentially("ask about the moss")
  await box.press("Enter")
  await expect(said(page, "ask about the moss")).toContainText("Voltaire")
  await expect(said(page, "Only between us.")).toBeVisible()
  expect(provider.shown()).toContain("ask about the moss")
  ferney(say("Hostas, too."))
  speaks(mira, "What else, @ferney_g_bot?")
  await expect(said(page, "Hostas, too.")).toBeVisible()
  expect(provider.shown()).toContain("What else")
  expect(provider.shown()).not.toMatch(/ask about the moss|Only between us/)
  expect([...first.sent, ...second.sent].join()).not.toMatch(/moss|Only between us/)

  // What it writes down while the user writes is not lost, and neither are their words.
  await page.getByRole("link", { name: "Settings of Garden" }).click()
  const memory = page.getByRole("region", { name: "What Ferney remembers of this group" })
  await memory.getByRole("textbox").fill("Mira has the garden.")
  const { promise: pressed, resolve: press } = Promise.withResolvers<void>()
  await page.route("**/GetGroupMemory", async (route) => {
    await pressed
    await route.continue()
  })
  ferney(
    { calls: [["edit_memory", { old_text: "", new_text: "It is a shady one." }]] },
    say("Yes."),
  )
  speaks(mira, "Will you remember that, @ferney_g_bot?")
  await expect.poll(() => first.sent.at(-1)).toBe("Yes.")
  const refused = page.waitForResponse(/SetGroupMemory$/)
  await memory.getByRole("button", { name: "Save" }).click()
  expect((await refused).ok()).toBe(false)
  press()
  await expect(memory.getByRole("alert")).toContainText("was changed meanwhile")
  await expect(memory.getByRole("textbox")).toHaveValue("Mira has the garden.")
  await memory.getByRole("button", { name: "Save" }).click()
  await expect(memory.getByRole("alert")).toHaveCount(0)
  await memory.getByRole("button", { name: "Earlier versions" }).click()
  await memory.getByRole("button", { name: "Version 1" }).click()
  await expect(memory.getByText("It is a shady one.")).toBeVisible()
  await page.reload()
  await expect(memory.getByRole("textbox")).toHaveValue("Mira has the garden.")

  // The tests after this one begin without Telegram, and Ferney has the default model.
  await Promise.all(
    agents.map((agentId) => call("DisconnectIM", { agentId, platform: "telegram" })),
  )
  await giveModel(page, "Ferney")
  first.close()
  provider.close()
})
