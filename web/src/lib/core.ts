import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { createConnectTransport } from "@connectrpc/connect-web"
import { useSyncExternalStore } from "react"

import { AuthService } from "@rpc/letterati/v1/auth_pb"
import { SystemService } from "@rpc/letterati/v1/system_pb"

export const transport = createConnectTransport({ baseUrl: `${location.origin}/rpc` })
const auth = createClient(AuthService, transport)
const system = createClient(SystemService, transport)

export type Core =
  | { state: "connecting" }
  | { state: "connected"; version: string; startedAt: number }
  | { state: "lost" }
  | { state: "logged-out" }

/** The core beats every 15 seconds; a laptop that slept keeps a dead
 * connection open without an error, so silence counts as one. */
const silence = 40_000
const retry = 3_000

let core: Core = { state: "connecting" }
const listeners = new Set<() => void>()
let stop: AbortController | undefined
/** Ends the wait before the next try. */
let hurry = () => {}

function tell(next: Core) {
  core = next
  for (const listener of listeners) listener()
}

async function follow(signal: AbortSignal) {
  while (!signal.aborted) {
    const quiet = new AbortController()
    let timer = setTimeout(() => quiet.abort(), silence)
    let state: "lost" | "logged-out" = "lost"
    try {
      // oxlint-disable-next-line no-await-in-loop -- one connection at a time
      for await (const m of system.watch({}, { signal: AbortSignal.any([signal, quiet.signal]) })) {
        clearTimeout(timer)
        timer = setTimeout(() => quiet.abort(), silence)
        tell({
          state: "connected",
          version: m.version,
          startedAt: m.startedAt ? timestampMs(m.startedAt) : 0,
        })
      }
    } catch (error) {
      if (ConnectError.from(error).code === Code.Unauthenticated) state = "logged-out"
    } finally {
      clearTimeout(timer)
    }
    if (signal.aborted) return
    if (core.state !== state) tell({ state })
    // Logged out it goes on trying as well: another tab may log in.
    // oxlint-disable-next-line no-await-in-loop
    await new Promise<void>((done) => {
      hurry = done
      setTimeout(done, retry)
    })
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  if (!stop) {
    stop = new AbortController()
    void follow(stop.signal)
  }
  return () => {
    listeners.delete(listener)
    if (listeners.size === 0) {
      stop?.abort()
      stop = undefined
    }
  }
}

export const useCore = () => useSyncExternalStore(subscribe, () => core)

/** One browser has one session, so its other tabs hear of it at once. The core
 * would tell them too, with its next heartbeat. */
const tabs = new BroadcastChannel("letterati.session")
tabs.addEventListener("message", ({ data }) => {
  if (data === "logged-in") hurry()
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
  hurry()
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
