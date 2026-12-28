// The service worker: shows what the push service of the browser brings, when no page has to
// be open. It keeps nothing, and what the pages load goes past it.

import { notification_new, notification_test } from "@/paraglide/messages"

import { pickLocale } from "./lib/pick-locale"

/** What the core sends: internal/push. */
interface Told {
  test: boolean
  /** The one that wrote, by its id, its handle and its name. */
  agent: string
  handle: string
  name: string
  /** The last message it is about. */
  event: number
  /** How many there are to read, of all agents. */
  unread: number
}

/** What a page finds with a notification: lib/notifications.ts. */
export type Kept = Partial<Pick<Told, "agent" | "handle" | "event">>

interface Page {
  url: string
  focus(): Promise<unknown>
  postMessage(message: unknown): void
}

/** As much of its surroundings as it uses. Those of a page and of a worker are not known to
 * TypeScript side by side. */
interface Surroundings {
  registration: ServiceWorkerRegistration
  clients: {
    matchAll(which: { type: "window"; includeUncontrolled: true }): Promise<Page[]>
    openWindow(url: string): Promise<unknown>
  }
  skipWaiting(): Promise<void>
  addEventListener(
    kind: "install" | "push" | "notificationclick",
    does: (
      event: Event & {
        data?: { json(): Partial<Told> }
        notification: Notification
        waitUntil(done: Promise<unknown>): void
      },
    ) => void,
  ): void
}
const here = globalThis as unknown as Surroundings

/** The language of the pages, which registered it by this address. */
const locale = pickLocale(new URLSearchParams(location.search).get("lang"), navigator.languages)

const pages = () => here.clients.matchAll({ type: "window", includeUncontrolled: true })

here.addEventListener("install", (event) => event.waitUntil(here.skipWaiting()))

// A browser takes the right to push from who shows nothing, so that comes first, whatever was
// sent, and nothing it waits for.
here.addEventListener("push", (event) => {
  let told: Partial<Told> = {}
  try {
    told = event.data?.json() ?? {}
  } catch {
    // It can be shown without.
  }
  event.waitUntil(show(told))
})

async function show({ test, agent, handle, name, event, unread }: Partial<Told>) {
  await here.registration.showNotification(name || "Letterati", {
    body: test ? notification_test({}, { locale }) : notification_new({}, { locale }),
    icon: "/icon-512.png",
    lang: locale,
    // The next one of the same agent takes its place, and makes no sound again.
    tag: test ? "test" : (agent ?? "message"),
    data: { agent, handle, event } satisfies Kept,
  })
  if (test) return
  try {
    if (unread) await navigator.setAppBadge(unread)
  } catch {
    // This system has none, or did not allow it.
  }
  // It may have been read by the time this device woke up.
  // oxlint-disable-next-line unicorn/require-post-message-target-origin -- a page of ours
  for (const page of await pages()) page.postMessage("notified")
}

here.addEventListener("notificationclick", (event) => {
  event.notification.close()
  event.waitUntil(open((event.notification.data ?? {}) as Kept))
})

/** Goes to the conversation with the agent. A page that shows something else stays as it is,
 * for there may be something half written in it. */
async function open({ agent, handle }: Kept) {
  const paths = [agent, handle].filter(Boolean).map((one) => `/agents/${one}`)
  for (const page of await pages()) {
    const path = decodeURIComponent(new URL(page.url).pathname).replace(/\/$/, "")
    if (agent && !paths.includes(path)) continue
    try {
      // oxlint-disable-next-line no-await-in-loop -- only one is to come to the front
      await page.focus()
      return
    } catch {
      // It was closed meanwhile.
    }
  }
  await here.clients.openWindow(paths[0] ?? "/")
}
