import { execFileSync } from "node:child_process"

import { expect, test } from "@playwright/test"

import { connected } from "./openrouter"

// Ferney has had a machine of its own since skills.spec.ts, and it is the only container.

const label = "label=letterati.keeper=letterati-test-machine-e2e"
const docker = (...args: string[]) => execFileSync("docker", args, { encoding: "utf8" }).trim()

test("what an agent asks for gets to its machine, and the agent reads only that it did", async ({
  page,
}) => {
  const provider = await connected(page)
  const ask: [string, object] = [
    "ask_for_secret_file",
    {
      secrets: [{ name: "npm token", path: "Ferney:~/.secrets/npm" }],
      url: "https://registry.example/tokens",
      replace: null,
    },
  ]
  const unlock: [string, object] = [
    "ask_for_secret_input",
    {
      name: "passphrase",
      command: 'read -r given; [ "$given" = swordfish ] || { echo "Bad passphrase" >&2; exit 2; }',
      space: "Ferney",
      directory: null,
      url: null,
    },
  ]
  // It rests after each, so that it is what the user enters that wakes it. Otherwise it says
  // all of this at once, and wakes in the next test, where it takes an answer meant for that.
  const rest = { calls: [] }
  provider.will(
    { calls: [ask] },
    { calls: [["say", { text: "I need the token to publish." }]] },
    rest,
    { calls: [unlock, ["say", { text: "Now the key is locked." }]] },
    rest,
    { calls: [["say", { text: "It is published." }]] },
  )
  const side = page.getByRole("navigation", { name: "Main" })
  const row = side.getByRole("link", { name: /^Ferney/ })
  await row.click()
  await page.getByRole("textbox").fill("Publish the package.")
  await page.getByRole("textbox").press("Enter")

  const talk = page.getByRole("log")
  const token = talk.getByRole("region", { name: "Ferney asks you to enter npm token" })
  await expect(token.getByText("Ferney:~/.secrets/npm")).toBeVisible({ timeout: 30_000 })
  await expect(row).toContainText("To enter")
  await expect(token.getByRole("link")).toHaveAttribute("href", "https://registry.example/tokens")
  await token.getByLabel("npm token", { exact: true }).fill("npm_0123")
  await token.getByRole("button", { name: "Write" }).click()
  await expect(talk.getByText("npm token written")).toBeVisible()
  const machine = docker("ps", "--quiet", "--filter", label)
  expect(
    docker("exec", machine, "sh", "-c", "cd /home/agent/.secrets; stat -c %a npm; cat npm"),
  ).toBe("600\nnpm_0123")

  // It wakes, and asks for what only a command is to have.
  const key = talk.getByRole("region", { name: "Ferney asks you to enter passphrase" })
  const field = key.getByLabel("passphrase", { exact: true })
  await field.fill("marlin")
  await field.press("Enter")
  await expect(key.getByRole("alert")).toHaveText("The command failed: Bad passphrase")
  await expect(field).toHaveValue("")
  await field.fill("swordfish")
  await field.press("Enter")
  await expect(talk.getByText("passphrase submitted")).toBeVisible()
  await expect(talk.getByText("It is published.")).toBeVisible({ timeout: 30_000 })
  await expect(row).not.toContainText("To enter")
  expect(provider.shown()).toContain("Ferney:~/.secrets/npm")
  expect(provider.shown()).not.toMatch(/npm_0123|marlin/)
  await expect(page.getByText("is writing")).toBeHidden()
  provider.close()
})
