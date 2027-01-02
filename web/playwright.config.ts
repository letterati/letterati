import { accessSync, constants } from "node:fs"

import { defineConfig, devices } from "@playwright/test"

import { port as kibotos } from "./e2e/kibotos"
import { port as lark } from "./e2e/lark"
import { session } from "./e2e/session"
import { port as telegram } from "./e2e/telegram"

// Below the range Linux takes the ports of outgoing connections from (32768 and
// up): any program on the machine could hold one there. So are the others.
const port = 27880
const keeper = "test-results/keeper.sock"

// Without a window Chromium draws on the processor, even where there is a graphics
// card: one light then keeps eight cores busy. With one it takes hardly any.
const graphics = () => {
  try {
    accessSync("/dev/dri/renderD128", constants.R_OK | constants.W_OK)
    return ["--use-angle=gl-egl", "--ignore-gpu-blocklist"]
  } catch {
    return []
  }
}

/** One file after another, each with a project of its own, by which it can be asked for. */
const inTurn = (after: string, files: string[]) =>
  files.map((file, i) => ({
    name: file,
    testMatch: `${file}.spec.ts`,
    dependencies: [i ? files[i - 1]! : after],
    use: { ...devices["Desktop Chrome"], storageState: session },
  }))

// The real core with the built Web UI in it, so its security policy applies.
export default defineConfig({
  testDir: "e2e",
  outputDir: "test-results",
  forbidOnly: !!process.env.CI,
  reporter: "list",
  // One core for all of them, and one user, who is at one page at a time.
  workers: 1,
  // An agent waits three seconds for more words before it begins. Of the usual
  // five that leaves two for all the rest, too few on a busy machine.
  expect: { timeout: 10_000 },
  use: {
    // By this name, since a browser has no passkeys for an IP address.
    baseURL: `http://localhost:${port}`,
    trace: "retain-on-failure",
    actionTimeout: 5_000,
    // The light is drawn on the graphics card. Where there is none, as in CI,
    // its frames would take most of the time.
    contextOptions: { reducedMotion: "reduce" },
    launchOptions: { args: graphics() },
  },
  projects: [
    // Only one login code works at a time, so the tests that need one run
    // first and in turn. They leave a session for the others.
    { name: "login", testMatch: "login.setup.ts", use: devices["Desktop Chrome"] },
    // All share one core and its agents, and each file leaves behind what the next one
    // begins with. An agent wakes only once in a core.
    ...inTurn("login", ["notifications", "models", "first-letter", "chat", "several"]),
    // From here on there are two ways, and neither needs the other: the CI goes them on
    // two machines at once. This one is about talking. Nobody may be at a page as it
    // begins, and the names the others know are gone after its last file.
    ...inTurn("several", [
      "presence",
      "im",
      "groups",
      "lark",
      "rooms",
      "timeline",
      "favorites",
      "agents",
    ]),
    // And this one about what agents have and work with. The machine that Ferney gets in
    // skills.spec.ts goes in containers.spec.ts, and those behind it begin without a Space.
    ...inTurn("several", [
      "memory",
      "reminders",
      "skills",
      "secrets",
      "containers",
      "kibotos",
      "spaces",
      "coding",
      "files",
      "forwards",
      "model-lists",
    ]),
    // The browser has a microphone in which it beeps, and lets the page use it.
    {
      name: "speech",
      testMatch: "speech.spec.ts",
      dependencies: ["model-lists"],
      use: {
        ...devices["Desktop Chrome"],
        storageState: session,
        launchOptions: {
          args: [
            ...graphics(),
            "--use-fake-device-for-media-stream",
            "--use-fake-ui-for-media-stream",
          ],
        },
      },
    },
  ],
  webServer: [
    // What it makes, `mise run test-e2e` takes away by its name.
    {
      command: `../bin/letterati keeper -keeper ${keeper} -machine-name letterati-test-machine-e2e -machine-image "$LETTERATI_TEST_MACHINE_IMAGE" -machine-memory-gb 1`,
      wait: { stderr: /starting the keeper/ },
    },
    {
      command: `../bin/letterati serve -keeper ${keeper} -listen 127.0.0.1:${port} -database-url "$LETTERATI_E2E_DATABASE_URL" -storage-url "$LETTERATI_E2E_STORAGE_URL" -max-file-mb 2 -key-file test-results/letterati.key -telegram-api http://127.0.0.1:${telegram} -lark-api http://127.0.0.1:${lark} -kibotos-api http://127.0.0.1:${kibotos} -model-catalog "" -public-url http://localhost:${port} -forward-url http://links.localhost:${port}`,
      url: `http://127.0.0.1:${port}/healthz`,
    },
  ],
})
