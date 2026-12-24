import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { createConnectTransport } from "@connectrpc/connect-web"

import { AuthService } from "@rpc/letterati/v1/auth_pb"
import { SystemService, type WatchResponse } from "@rpc/letterati/v1/system_pb"

import { store } from "./store"
import { follow } from "./stream"
import { uuid } from "./uuid"

export const baseUrl = `${location.origin}/rpc`
export const transport = createConnectTransport({ baseUrl })
const auth = createClient(AuthService, transport)
const system = createClient(SystemService, transport)

export type Core =
  | { state: "connecting" }
  | { state: "connected"; version: string; migration: number; startedAt: number }
  | { state: "lost" }
  | { state: "logged-out" }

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
  stream = follow({
    open: (signal) => system.watch({ after: last, pageId }, { signal }),
    heard(told) {
      last = told.lastEvent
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
      const state = out ? "logged-out" : "lost"
      if (core.get().state !== state) core.set({ state })
    },
  })
  return stream.stop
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

/** Why logging in failed; nothing when it did not. */
export async function login(code: string): Promise<"wrong" | "too-many" | "failed" | undefined> {
  try {
    await auth.login({ code })
  } catch (error) {
    const why = ConnectError.from(error).code
    if (why === Code.InvalidArgument) return "wrong"
    return why === Code.ResourceExhausted ? "too-many" : "failed"
  }
  stream?.hurry()
  // oxlint-disable-next-line unicorn/require-post-message-target-origin -- a channel has none
  tabs.postMessage("logged-in")
  return undefined
}

/** The page is loaded anew, so that nothing it knew stays in memory. */
export async function logout() {
  await auth.logout({})
  // oxlint-disable-next-line unicorn/require-post-message-target-origin -- a channel has none
  tabs.postMessage("logged-out")
  location.replace("/")
}
