import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { createConnectTransport } from "@connectrpc/connect-web"

import { SystemService } from "@rpc/letterati/v1/system_pb"

import { baseUrl, isLoggedOut, listen, pageId } from "./core"
import { allowSound, canSound } from "./sound"

/** The core forgets a page that has said nothing for 15 seconds. */
const every = 5_000

/** What says that a page is about to go still arrives when it has gone. */
const system = createClient(
  SystemService,
  createConnectTransport({
    baseUrl,
    fetch: (input, init) => fetch(input, { ...init, keepalive: true }),
  }),
)

let reports = 0n
/** How often the user did something at this page, and when they last did. Opening
 * it is the first time, if they are at it. */
let uses = 0n
let used = 0
let gone = false
/** The conversation whose end is on the screen, and the one the core knows of. */
let shown: string | undefined
let told: string | undefined
/** The private chat whose page this is. */
let open: string | undefined
/** Since when the core runs that was reported to; 0 before there is one. */
let core = 0

const visible = () => !gone && document.visibilityState === "visible"

function report() {
  if (!core || isLoggedOut()) return
  told = document.hasFocus() ? shown : undefined
  system
    .reportPage(
      {
        pageId,
        number: ++reports,
        visible: visible(),
        uses,
        idleMs: BigInt(Math.max(0, Date.now() - used)),
        readingId: told,
        sounds: canSound(),
        openId: open,
      },
      { timeoutMs: 3000 },
    )
    // The next one says it all again.
    .catch(() => {})
}

function acted() {
  const before = used
  uses++
  used = Date.now()
  // The core counts in minutes; more often, the next report is soon enough.
  if (used - before > 30_000) report()
}

/** Only what somebody does with their hands. A page that scrolls by itself, comes
 * into sight or finds the core again was not used for that. */
function pressed(e: Event) {
  if (!e.isTrusted || !visible()) return
  // Not by scrolling, and with a finger only once it is lifted.
  if (e.type !== "wheel") allowSound()
  acted()
}

/** Tells the core whether the user is at this page, for as long as it is open. */
export function watchPresence() {
  if (document.hasFocus()) acted()
  for (const kind of ["keydown", "pointerdown", "pointerup", "wheel"])
    document.addEventListener(kind, pressed, { capture: true, passive: true })
  window.addEventListener("focus", () => {
    acted()
    report()
  })
  window.addEventListener("blur", report)
  document.addEventListener("visibilitychange", report)
  window.addEventListener("pagehide", () => {
    gone = true
    report()
  })
  window.addEventListener("pageshow", () => {
    gone = false
    report()
  })
  setInterval(() => visible() && report(), every)
  // One that has just started knows of no page.
  listen(({ startedAt }) => {
    const now = startedAt ? timestampMs(startedAt) : 0
    if (now === core) return
    core = now
    report()
  })
}

/** Says which private chat the page shows, wherever in it one is; nothing when it
 * shows none. The agent there is told whether the user looks on. */
export function opens(conversationId: string | undefined) {
  open = conversationId
  report()
}

let soon: ReturnType<typeof setTimeout> | undefined

/** Says which conversation has its end on the screen; nothing when none has. New
 * words push the end away for a moment, which nobody has to know. */
export function shows(conversationId: string | undefined) {
  shown = conversationId
  clearTimeout(soon)
  soon = setTimeout(() => {
    if (shown !== told && document.hasFocus()) report()
  }, 300)
}
