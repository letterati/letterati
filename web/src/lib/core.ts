import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { createConnectTransport } from "@connectrpc/connect-web"

import { AuthService } from "@rpc/letterati/v1/auth_pb"
import { SystemService } from "@rpc/letterati/v1/system_pb"

import { store } from "./store"
import { follow } from "./stream"

export const transport = createConnectTransport({ baseUrl: `${location.origin}/rpc` })
const auth = createClient(AuthService, transport)
const system = createClient(SystemService, transport)

export type Core =
  | { state: "connecting" }
  | { state: "connected"; version: string; startedAt: number }
  | { state: "lost" }
  | { state: "logged-out" }

let stream: ReturnType<typeof follow> | undefined

const core = store<Core>({ state: "connecting" }, () => {
  stream = follow({
    open: (signal) => system.watch({}, { signal }),
    heard: (beat) =>
      core.set({
        state: "connected",
        version: beat.version,
        startedAt: beat.startedAt ? timestampMs(beat.startedAt) : 0,
      }),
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
