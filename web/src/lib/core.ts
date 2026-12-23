import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { createConnectTransport } from "@connectrpc/connect-web"
import { useSyncExternalStore } from "react"

import { SystemService } from "@rpc/letterati/v1/system_pb"

const client = createClient(
  SystemService,
  createConnectTransport({ baseUrl: `${location.origin}/rpc` }),
)

export type Core =
  | { state: "connecting" }
  | { state: "connected"; version: string; startedAt: number }
  | { state: "lost" }

/** The core beats every 15 seconds; a laptop that slept keeps a dead
 * connection open without an error, so silence counts as one. */
const silence = 40_000
const retry = 3_000

let core: Core = { state: "connecting" }
const listeners = new Set<() => void>()
let stop: AbortController | undefined

function tell(next: Core) {
  core = next
  for (const listener of listeners) listener()
}

async function follow(signal: AbortSignal) {
  while (!signal.aborted) {
    const quiet = new AbortController()
    let timer = setTimeout(() => quiet.abort(), silence)
    try {
      // oxlint-disable-next-line no-await-in-loop -- one connection at a time
      for await (const m of client.watch({}, { signal: AbortSignal.any([signal, quiet.signal]) })) {
        clearTimeout(timer)
        timer = setTimeout(() => quiet.abort(), silence)
        tell({
          state: "connected",
          version: m.version,
          startedAt: m.startedAt ? timestampMs(m.startedAt) : 0,
        })
      }
    } catch {
      // Whatever ended it, the answer is the same: say so and try again.
    } finally {
      clearTimeout(timer)
    }
    if (signal.aborted) return
    tell({ state: "lost" })
    // oxlint-disable-next-line no-await-in-loop
    await new Promise((done) => setTimeout(done, retry))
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
