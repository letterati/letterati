import { readFile } from "node:fs/promises"

import { devices, expect, type Page, test } from "@playwright/test"

import { administer } from "./admin"
import { connected } from "./openrouter"
import { session } from "./session"

// Ferney has a machine of its own and writes Skills down there. Voltaire has none.
test.describe.configure({ mode: "serial" })

const part = (page: Page, name: string) => page.getByRole("region", { name, exact: true })

const command = (script: string): [string, object] => [
  "run_command",
  {
    command: script,
    directory: null,
    input: null,
    keep_input: null,
    timeout: null,
    wait: 100,
    space: null,
  },
]
const skill = (name: string, description: string, text: string) =>
  `mkdir -p ~/skills/${name}/scripts; printf -- '---\\nname: ${name}\\ndescription: ${description}\\n---\\n${text}\\n' > ~/skills/${name}/SKILL.md`

/** Says something to Ferney, and waits until it has answered and rests. */
async function tells(page: Page, text: string, answer: string) {
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Ferney" }).click()
  await page.getByRole("textbox").fill(text)
  await page.getByRole("textbox").press("Enter")
  await expect(page.getByRole("log").getByText(answer)).toBeVisible({ timeout: 60_000 })
}

test("what an agent wrote down is shown to the owner, with what was not taken", async ({
  page,
}) => {
  test.slow()
  await page.goto("/admin/spaces")
  await page.getByRole("main").getByRole("link", { name: "Ferney" }).click()
  await expect(part(page, "State").getByText("Connected")).toBeVisible({ timeout: 60_000 })

  const provider = await connected(page)
  provider.will(
    {
      calls: [
        command(
          `${skill("bake-bread", "How to bake bread.", "Knead for ten minutes.")}; echo knead > ~/skills/bake-bread/scripts/knead.sh; ${skill("mend-socks", "How to mend socks.", "Take wool.")}`,
        ),
      ],
    },
    { calls: [["say", { text: "Written down." }]] },
  )
  await tells(page, "Keep how you did that.", "Written down.")
  await expect(page.getByText("bake-bread")).toHaveCount(0) // the front says nothing of it

  await administer(page, "Ferney")
  await page.getByRole("link", { name: "Skills", exact: true }).click()
  await expect(page.getByRole("heading", { name: "Ferney Skills" })).toBeVisible()
  const kept = part(page, "Skills")
  await expect(async () => {
    await page.reload()
    await expect(kept.getByText("How to mend socks.")).toBeVisible({ timeout: 1_000 })
  }).toPass()
  await expect(page.getByText(/^Last synchronized: /)).toBeVisible()

  await page.goto("/")
  provider.will(
    {
      calls: [
        command(
          `rm -r ~/skills/mend-socks; mkdir ~/skills/sketch; ${skill("bake-bread", "How to bake any bread.", "Knead for twelve minutes.")}`,
        ),
      ],
    },
    { calls: [["say", { text: "It is better now." }]] },
  )
  await tells(page, "Twelve minutes.", "It is better now.")
  expect(provider.shown()).toContain("How to bake bread.") // it was told of it
  await page.goto("/admin")
  await administer(page, "Ferney")
  await page.getByRole("link", { name: "Skills", exact: true }).click()
  await expect(async () => {
    await page.reload()
    await expect(kept.getByText("How to bake any bread.")).toBeVisible({ timeout: 1_000 })
  }).toPass()

  const refused = part(page, "Directories not accepted")
  await expect(refused.getByText("sketch")).toBeVisible()
  await expect(refused.getByText("There is no SKILL.md in the directory.")).toBeVisible()
  await expect(refused.getByText(/^Since /)).toBeVisible()

  await kept.getByRole("button", { name: "bake-bread" }).click()
  await expect(kept.getByText("Knead for twelve minutes.")).toBeVisible()
  const saved = page.waitForEvent("download")
  await kept.getByRole("link", { name: "Download scripts/knead.sh" }).click()
  const file = await saved
  expect(file.suggestedFilename()).toBe("knead.sh")
  expect(await readFile(await file.path(), "utf8")).toBe("knead\n")
  await kept.getByRole("button", { name: "All versions" }).click()
  await kept.getByRole("button", { name: "Version 1" }).click()
  await expect(kept.getByText("Knead for ten minutes.")).toBeVisible()

  const gone = part(page, "Deleted Skills")
  await gone.getByRole("button", { name: "mend-socks" }).click()
  await gone.getByRole("button", { name: "Version 2" }).click()
  await expect(gone.getByText("This version records the deletion.")).toBeVisible()
  await gone.getByRole("button", { name: "Version 1" }).click()
  await expect(gone.getByText("Take wool.")).toBeVisible()
  await expect(page.getByRole("main").getByRole("textbox")).toHaveCount(0)
  provider.close()
})

test("on a phone too, and one without a Space has none", async ({ browser, baseURL }) => {
  const phone = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL,
    storageState: session,
    reducedMotion: "reduce",
  })
  const page = await phone.newPage()
  await page.goto("/admin")
  await page.getByRole("link", { name: "Voltaire" }).click()
  await page.getByRole("link", { name: "Skills" }).click()
  await expect(page.getByText(/^This agent has no main Space of its own\./)).toBeVisible()
  await expect(page.getByText(/^There are no Skills yet\./)).toBeVisible()
  await page.getByRole("link", { name: "Back" }).click()
  await page.getByRole("link", { name: "Back" }).click()
  await page.getByRole("link", { name: "Ferney" }).click()
  await page.getByRole("link", { name: "Skills" }).click()
  const kept = part(page, "Skills")
  await kept.getByRole("button", { name: "bake-bread" }).click()
  await expect(kept.getByText("Knead for twelve minutes.")).toBeVisible()
  await expect(kept.getByRole("link", { name: "Download scripts/knead.sh" })).toBeVisible()
  await expect(part(page, "Directories not accepted").getByText("sketch")).toBeVisible()
  // Nothing is wider than the screen.
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.goto("/admin/agents/00000000-0000-4000-8000-000000000000/skills")
  await expect(page.getByText("Nothing at this address")).toBeVisible()
  await phone.close()
})
