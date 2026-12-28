import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { createConnectTransport } from "@connectrpc/connect-web"

import { type CodingSound, SystemService } from "@rpc/letterati/v1/system_pb"

import { baseUrl, isLoggedOut, listen, pageId } from "./core"
import { allowSound, canSound, play } from "./sound"
import { store } from "./store"
import { type Idleness, watchIdleness } from "./system-idle"

/** The core forgets a page that has said nothing for 15 seconds. */
const every = 5_000
/** How long after they last did something the user still counts as being there, as
 * the core has it: they chose it. */
const away = store(15)
export const useAwayMinutes = away.use

/** What says that a page is about to go still arrives when it has gone. */
const reporter = createClient(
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
/** What the system says where the user lets this browser ask it: that nobody has done
 * anything on the whole device, or that its screen is locked. */
let system: Idleness = { idle: false, locked: false }
/** The private chat whose page this is. */
let open: string | undefined
/** Since when the core runs that was reported to; 0 before there is one. */
let core = 0

const visible = () => !gone && document.visibilityState === "visible"
/** Nobody sees there what agents say. */
const inAdministration = () => /^\/admin(\/|$)/.test(location.pathname)

/** Whether the user is at this page and looks at it: what is on the screen, they see. */
export const attending = () =>
  visible() && document.hasFocus() && Date.now() - used < away.get() * 60_000

const heard = new Set<() => void>()

/** Hears whenever the user does something at this page, or comes to it, until what it
 * returns is called. */
export function onUse(then: () => void) {
  heard.add(then)
  return () => void heard.delete(then)
}

function report() {
  if (!core || isLoggedOut()) return
  reporter
    .reportPage(
      {
        pageId,
        number: ++reports,
        // A locked one shows nothing, and may be told of what comes.
        visible: visible() && !system.locked,
        uses,
        idleMs: BigInt(Math.max(0, Date.now() - used)),
        focused: document.hasFocus(),
        inAdministration: inAdministration(),
        messageSounds: canSound("messages"),
        openId: open,
      },
      { timeoutMs: 3000 },
    )
    // The next one says it all again.
    .catch(() => {})
}

function acted() {
  // Unlocking the screen may give the window the focus, and is not doing something here.
  if (system.idle || system.locked) return
  const before = used
  uses++
  used = Date.now()
  // The core counts in minutes; more often, the next report is soon enough.
  if (used - before > 30_000) report()
  for (const then of heard) then()
}

/** Only what somebody does with their hands. A page that scrolls by itself, comes
 * into sight or finds the core again was not used for that. */
function pressed(e: Event) {
  if (!e.isTrusted || !visible()) return
  // Not by scrolling, and with a finger only once it is lifted.
  if (e.type !== "wheel") allowSound()
  acted()
}

/** Counts what the user did in a terminal within this page. That is a document of its own,
 * and says so only of their own hands. */
export const usedWithin = () => {
  if (visible()) acted()
}

/** It can only have the user leave earlier. Once the system is in use again, they still
 * have to do something here to be back. */
function noticed(now: Idleness) {
  system = now
  if (now.idle || now.locked) used = 0
  report()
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
  listen(({ awayMinutes }) => {
    if (awayMinutes !== away.get()) away.set(awayMinutes)
    watchIdleness(awayMinutes, noticed)
  })
  listen(({ messageSound, codingSounds }) => {
    // They may have come here meanwhile, and see it.
    if (messageSound && canSound("messages") && !document.hasFocus()) void play("message")
    if (canSound("codingAgents") && !inAdministration())
      for (const sound of codingSounds) void claim(sound)
  })
}

/** Asks for the sound for a coding agent, whether the page can be seen or not. The core
 * gives it to the one used last. */
async function claim({ id, needsUser }: CodingSound) {
  try {
    const idleMs = BigInt(Math.max(0, Date.now() - used))
    const { granted } = await reporter.claimCodingSound({ id, idleMs }, { timeoutMs: 3000 })
    if (granted) await play(needsUser ? "needsUser" : "done")
  } catch {
    // Another page may make it, and it is not made up for.
  }
}

let there = inAdministration()

/** To be called when the address is another one. Only whether that leads into the
 * administration or out of it is for the core to know. */
export function moved() {
  if (there === inAdministration()) return
  there = !there
  report()
}

/** Says which private chat the page shows, wherever in it one is; nothing when it
 * shows none. The agent there is told whether the user looks on. */
export function opens(conversationId: string | undefined) {
  open = conversationId
  report()
}
