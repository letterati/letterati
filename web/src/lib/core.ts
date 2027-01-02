import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { createConnectTransport } from "@connectrpc/connect-web"

import { AuthService } from "@rpc/letterati/v1/auth_pb"
import { SystemService, type WatchResponse } from "@rpc/letterati/v1/system_pb"

import { hearLive } from "./live"
import { store } from "./store"
import { follow } from "./stream"
import { uuid } from "./uuid"

export const baseUrl = `${location.origin}/rpc`
export const transport = createConnectTransport({ baseUrl })
const auth = createClient(AuthService, transport)
const system = createClient(SystemService, transport)

export type Core =
  | { state: "connecting" }
  /** It has not answered since the page was opened, or since somebody logged out, so there is
   * nothing to show. */
  | { state: "unreached" }
  | { state: "connected"; version: string; migration: number; startedAt: number }
  | { state: "lost" }
  | { state: "logged-out" }

/** How long after it was asked for the page stays blank for an answer. The service worker may
 * have waited as long before it gave the one that it keeps. */
const patience = 3_000

/** What the core knows this page by, until it is loaded anew. */
export const pageId = uuid()

/** The one stream there is of the core, so that many tabs find room in the
 * few connections a browser opens to one address. */
let stream: ReturnType<typeof follow> | undefined
/** The last event it told of. */
let last: bigint | undefined
const listeners: ((told: WatchResponse) => void)[] = []

/** Hears all that the core tells, for as long as the page is open. */
export const listen = (heard: (told: WatchResponse) => void) => void listeners.push(heard)

const core = store<Core>({ state: "connecting" }, () => {
  const late = setTimeout(
    () => core.get().state === "connecting" && core.set({ state: "unreached" }),
    Math.max(1_000, patience - performance.now()),
  )
  const following = follow({
    open: (signal) => system.watch({ after: last, pageId }, { signal }),
    heard(told) {
      if (told.liveOnly) {
        hearLive(told.live, true)
        return
      }
      last = told.lastEvent
      hearLive(told.live, false, told.rooms)
      for (const heard of listeners) heard(told)
      const { version } = told
      const migration = Number(told.migration)
      const startedAt = told.startedAt ? timestampMs(told.startedAt) : 0
      const now = core.get()
      if (now.state !== "connected" || now.version !== version || now.startedAt !== startedAt)
        core.set({ state: "connected", version, migration, startedAt })
    },
    // Logged out it goes on trying as well: another tab may log in.
    ended(error) {
      const out = error && ConnectError.from(error).code === Code.Unauthenticated
      const was = core.get().state
      const shown = was === "connected" || was === "lost"
      const state = out ? "logged-out" : shown ? "lost" : "unreached"
      if (was !== state) core.set({ state })
    },
  })
  stream = following
  return () => {
    clearTimeout(late)
    following.stop()
  }
})

export const useCore = core.use
export const isLoggedOut = () => core.get().state === "logged-out"

/** One browser has one session, so its other tabs hear of it at once. The core
 * would tell them too, with its next heartbeat. */
const tabs = new BroadcastChannel("letterati.session")
tabs.addEventListener("message", ({ data }) => {
  if (data === "logged-in") stream?.hurry()
  else location.reload()
})

/** Has this page and the browser's other tabs go on once there is a session. */
export function loggedIn() {
  stream?.hurry()
  // oxlint-disable-next-line unicorn/require-post-message-target-origin -- a channel has none
  tabs.postMessage("logged-in")
}

export async function login(code: string) {
  await auth.login({ code })
  loggedIn()
}

/** The page is loaded anew, so that nothing it knew stays in memory. */
export async function logout() {
  await auth.logout({})
  // Whoever is here next is told nothing by the icon either.
  void navigator.clearAppBadge?.().catch(() => {})
  // oxlint-disable-next-line unicorn/require-post-message-target-origin -- a channel has none
  tabs.postMessage("logged-out")
  location.replace("/")
}
