// The service worker: shows what the push service of the browser brings, when no page has to
// be open, and keeps the page's shell, so that Letterati opens where the core does not answer.
// Of what the core tells, and of files that were sent, it keeps nothing: that goes past it.

import { notification_new, notification_test } from "@/paraglide/messages"

import { pickLocale } from "./lib/pick-locale"
import { languageKept } from "./lib/worker"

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

/** What belongs to this build: vite.config.ts. There is none on the dev server, where nothing is
 * kept. */
declare const SHELL: { version: string; files: string[] } | null
const build = SHELL

interface Asked extends Event {
  request: Request
  preloadResponse: Promise<Response | undefined>
  respondWith(answer: Promise<Response>): void
  waitUntil(done: Promise<unknown>): void
}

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
    claim(): Promise<void>
  }
  addEventListener(kind: "fetch", does: (event: Asked) => void): void
  addEventListener(
    kind: "install" | "activate" | "push" | "notificationclick",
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

/** The language of the pages, or the browser's before one was told. */
async function language() {
  const told = await caches.match("/", { cacheName: languageKept }).catch(() => {})
  return pickLocale((await told?.text()) ?? null, navigator.languages)
}

const pages = () => here.clients.matchAll({ type: "window", includeUncontrolled: true })

// Notifications do not wait for a shell that could not be had. It does not call skipWaiting: a
// page that was open before an upgrade goes on to others of its own build, which the core has no
// more and only the old one's cache. So a new one begins once no page is open, and until then the
// old one gives what the new has kept, too.
here.addEventListener("install", (event) => event.waitUntil(store().catch(() => {})))
here.addEventListener("activate", (event) => event.waitUntil(begin()))

const prefix = "letterati.shell."
const shell = () => caches.open(prefix + build?.version)
/** Whatever its address, a page is the same file. */
const start = "/"
/** How long the core has to answer before what is kept is shown. */
const patience = 3_000

/** Each build has its own. What cannot be had now is kept once a page loads it. */
async function store() {
  if (!build) return
  const kept = await shell()
  await Promise.allSettled(
    build.files.map(async (file) => {
      const answer = await fetch(file)
      if (answer.ok) await kept.put(file, answer)
    }),
  )
  const answer = await fetch(start, { cache: "no-store" })
  if (isPage(answer)) await kept.put(start, answer)
}

async function begin() {
  if (build) {
    const old = (await caches.keys()).filter(
      (name) => name.startsWith(prefix) && name !== prefix + build.version,
    )
    await Promise.all(old.map((name) => caches.delete(name)))
    // A page is asked for while this is still starting, which takes a phone a while.
    await here.registration.navigationPreload?.enable()
  }
  await here.clients.claim()
}

/** What the core answers with something else than the pages (internal/server). */
const others = /^\/(rpc|files|run|terminal|healthz)(\/|$)/

const isPage = (answer: Response) =>
  answer.ok && !answer.redirected && !!answer.headers.get("Content-Type")?.startsWith("text/html")

if (build)
  here.addEventListener("fetch", (event) => {
    const { method, mode, url } = event.request
    const { origin, pathname } = new URL(url)
    if (method !== "GET" || origin !== location.origin || others.test(pathname)) return
    if (mode === "navigate") event.respondWith(givePage(event))
    else if (pathname.startsWith("/assets/")) event.respondWith(giveFile(event))
  })

/** A page comes from the core whenever that answers, so that it is the newest. Otherwise it is
 * the last one that came, with the policy it came with, and says itself that the core does not
 * answer. A proxy before a core that is not there says so with a 5xx. */
async function givePage(event: Asked) {
  const kept = await shell()
  async function ask() {
    const answer = (await event.preloadResponse) ?? (await fetch(event.request))
    if (isPage(answer)) event.waitUntil(kept.put(start, answer.clone()).catch(() => {}))
    return answer
  }
  const asked = ask()
  // One that comes late is kept all the same.
  event.waitUntil(asked.catch(() => {}))
  const late = new Promise<undefined>((done) => setTimeout(done, patience))
  const answer = await Promise.race([asked, late]).catch(() => {})
  if (answer && answer.status < 500) return answer
  return (await kept.match(start)) ?? asked
}

/** What is built has its hash in its name, and never changes. */
async function giveFile(event: Asked) {
  const found = await caches.match(event.request)
  if (found) return found
  const answer = await fetch(event.request)
  if (answer.status === 200) {
    const copy = answer.clone()
    event.waitUntil(
      shell()
        .then((kept) => kept.put(event.request, copy))
        .catch(() => {}),
    )
  }
  return answer
}

// A browser takes the right to push from who shows nothing, so that comes first, whatever was
// sent, and it waits for nothing but what is at hand.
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
  const locale = await language()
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
