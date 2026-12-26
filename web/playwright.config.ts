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
const models = "models.spec.ts"
const first = "first-letter.spec.ts"
const chat = "chat.spec.ts"
const several = "several.spec.ts"
const memory = "memory.spec.ts"
const skills = "skills.spec.ts"
const reminders = "reminders.spec.ts"
const im = "im.spec.ts"
const onLark = "lark.spec.ts"
const presence = "presence.spec.ts"
const rooms = "rooms.spec.ts"
const spaces = "spaces.spec.ts"
const timeline = "timeline.spec.ts"
const lists = "model-lists.spec.ts"
const containers = "containers.spec.ts"
const cloud = "kibotos.spec.ts"
const coding = "coding.spec.ts"
const files = "files.spec.ts"
const forwards = "forwards.spec.ts"
const speech = "speech.spec.ts"
const agents = "agents.spec.ts"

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

// The real core with the built Web UI in it, so its security policy applies.
export default defineConfig({
  testDir: "e2e",
  outputDir: "test-results",
  forbidOnly: !!process.env.CI,
  reporter: "list",
  // An agent waits three seconds for more words before it begins. Of the usual
  // five that leaves two for all the rest, too few on a busy machine.
  expect: { timeout: 10_000 },
  use: {
    baseURL: `http://127.0.0.1:${port}`,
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
    ...[
      { name: "desktop", device: devices["Desktop Chrome"] },
      { name: "phone", device: devices["Pixel 7"] },
    ].map(({ name, device }) => ({
      name,
      testIgnore: [
        models,
        first,
        chat,
        several,
        memory,
        skills,
        reminders,
        im,
        onLark,
        presence,
        rooms,
        timeline,
        lists,
        spaces,
        containers,
        cloud,
        coding,
        files,
        forwards,
        speech,
        agents,
      ],
      dependencies: ["login"],
      use: { ...device, storageState: session },
    })),
    // It connects providers and takes them away again. All tests share one
    // core, and the page of the first letter, open in another test meanwhile,
    // would ask a provider for its models that is gone by then.
    {
      name: "models",
      testMatch: models,
      dependencies: ["desktop", "phone"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    // An agent wakes only once in a core, and the others expect none.
    {
      name: "first letter",
      testMatch: first,
      dependencies: ["models"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "chat",
      testMatch: chat,
      dependencies: ["first letter"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "several",
      testMatch: several,
      dependencies: ["chat"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "memory",
      testMatch: memory,
      dependencies: ["several"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "skills",
      testMatch: skills,
      dependencies: ["memory"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "reminders",
      testMatch: reminders,
      dependencies: ["skills"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "im",
      testMatch: im,
      dependencies: ["reminders"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "lark",
      testMatch: onLark,
      dependencies: ["im"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "presence",
      testMatch: presence,
      dependencies: ["lark"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "rooms",
      testMatch: rooms,
      dependencies: ["presence"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "timeline",
      testMatch: timeline,
      dependencies: ["rooms"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "model-lists",
      testMatch: lists,
      dependencies: ["timeline"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    // It takes away the machine that came with the first letter.
    {
      name: "containers",
      testMatch: containers,
      dependencies: ["model-lists"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    // These two begin and end without a Space.
    {
      name: "kibotos",
      testMatch: cloud,
      dependencies: ["containers"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "coding",
      testMatch: coding,
      dependencies: ["kibotos"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "spaces",
      testMatch: spaces,
      dependencies: ["coding"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "files",
      testMatch: files,
      dependencies: ["spaces"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    {
      name: "forwards",
      testMatch: forwards,
      dependencies: ["files"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
    // The browser has a microphone in which it beeps, and lets the page use it.
    {
      name: "speech",
      testMatch: speech,
      dependencies: ["forwards"],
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
    // The names the others know are gone after it.
    {
      name: "agents",
      testMatch: agents,
      dependencies: ["speech"],
      use: { ...devices["Desktop Chrome"], storageState: session },
    },
  ],
  webServer: [
    // What it makes, `mise run test-e2e` takes away by its name.
    {
      command: `../bin/letterati keeper -keeper ${keeper} -machine-name letterati-test-machine-e2e -machine-image "$LETTERATI_TEST_MACHINE_IMAGE" -machine-memory-gb 1`,
      wait: { stderr: /starting the keeper/ },
    },
    {
      command: `../bin/letterati serve -keeper ${keeper} -listen 127.0.0.1:${port} -database-url "$LETTERATI_E2E_DATABASE_URL" -storage-url "$LETTERATI_E2E_STORAGE_URL" -max-file-mb 2 -key-file test-results/letterati.key -telegram-api http://127.0.0.1:${telegram} -lark-api http://127.0.0.1:${lark} -kibotos-api http://127.0.0.1:${kibotos} -public-url http://127.0.0.1:${port} -forward-url http://links.localhost:${port}`,
      url: `http://127.0.0.1:${port}/healthz`,
    },
  ],
})
