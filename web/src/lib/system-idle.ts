import { shared } from "./preference"
import { store } from "./store"

/** What browsers with Chromium can tell of the whole device. TypeScript does not know it. */
interface Detector extends EventTarget {
  userState: "active" | "idle" | null
  screenState: "locked" | "unlocked" | null
  start(options: { threshold: number; signal: AbortSignal }): Promise<void>
}
const api = (
  globalThis as { IdleDetector?: { new (): Detector; requestPermission(): Promise<string> } }
).IdleDetector

export interface Idleness {
  idle: boolean
  locked: boolean
}

/** Whether the system is asked. A browser that was allowed to once may forbid it later. */
export type Standing = "unsupported" | "ready" | "denied" | "failed"

/** Off until the user turns it on in this browser. */
const wanted = shared("letterati.system-idle", (kept) => kept === "true")
const standing = store<Standing>(api ? "ready" : "unsupported")
export const useSystemIdle = () => ({ on: wanted.use(), standing: standing.use() })

/** The last ones it was asked to tell. */
let minutes = 0
let tell: (now: Idleness) => void = () => {}
/** What it goes by now, and what ends that. */
let running: string | undefined
let stop: AbortController | undefined

/** Tells whenever the device is left or comes into use again, while the user wants that. To
 * be called again when the minutes are others. */
export function watchIdleness(after: number, heard: (now: Idleness) => void) {
  if (!minutes) addEventListener("storage", follow)
  minutes = after
  tell = heard
  follow()
}

function follow() {
  const now = wanted.get() && api ? String(minutes) : undefined
  if (now === running) return
  running = now
  stop?.abort()
  tell({ idle: false, locked: false })
  if (!now) return
  stop = new AbortController()
  void ask(stop.signal)
}

async function ask(signal: AbortSignal) {
  try {
    const name = "idle-detection" as PermissionName
    const permission = await navigator.permissions.query({ name })
    if (signal.aborted) return
    permission.addEventListener("change", again, { signal })
    if (permission.state !== "granted") {
      standing.set(permission.state === "denied" ? "denied" : "failed")
      return
    }
    const detector = new api!()
    const changed = () => {
      if (signal.aborted) return
      tell({ idle: detector.userState === "idle", locked: detector.screenState === "locked" })
    }
    detector.addEventListener("change", changed, { signal })
    await detector.start({ threshold: minutes * 60_000, signal })
    if (signal.aborted) return
    standing.set("ready")
    changed()
  } catch {
    // Without it the user leaves a page as they do in any other browser.
    if (!signal.aborted) standing.set("failed")
  }
}

function again() {
  running = undefined
  follow()
}

/** To be called when the user presses something: only then may a browser ask them. */
export async function setSystemIdle(on: boolean) {
  if (on) {
    try {
      if ((await api!.requestPermission()) !== "granted") {
        standing.set("denied")
        return
      }
      standing.set("ready")
    } catch {
      standing.set("failed")
      return
    }
  }
  wanted.change(() => on)
  // Also when it was on already, and could not begin.
  again()
}
