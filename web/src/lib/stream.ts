/** The core says something every 15 seconds on every stream; a laptop that
 * slept keeps a dead connection open without an error, so silence counts as
 * one. */
const silence = 40_000
const retry = 3_000
/** After this long one that is well would have said something. */
const overdue = 17_000

/** Listens to a stream of the core, and opens it again whenever it ends. */
export function follow<T>({
  open,
  heard,
  ended,
}: {
  open(signal: AbortSignal): AsyncIterable<T>
  heard(message: T): void
  /** With the error it ended with, if it did. */
  ended?(error: unknown): void
}) {
  const stop = new AbortController()
  /** Ends the wait before the next try. */
  let wake: (() => void) | undefined
  let quiet = new AbortController()
  /** When it last said something; 0 while it has not answered. */
  let last = 0
  let hurried = false

  /** Has it try now: at once if it waits to, and anew if what it has is likely dead. */
  function hurry() {
    wake?.()
    if (Date.now() - last < overdue) return
    hurried = true
    quiet.abort()
  }
  // A phone that was put away comes back with a dead connection, and nobody who looks at the
  // page again should have to wait until that is noticed.
  const { signal } = stop
  window.addEventListener("online", hurry, { signal })
  document.addEventListener(
    "visibilitychange",
    () => document.visibilityState === "visible" && hurry(),
    { signal },
  )

  async function run() {
    while (!stop.signal.aborted) {
      quiet = new AbortController()
      last = 0
      hurried = false
      let timer = setTimeout(() => quiet.abort(), silence)
      let why: unknown
      try {
        // oxlint-disable-next-line no-await-in-loop -- one connection at a time
        for await (const message of open(AbortSignal.any([stop.signal, quiet.signal]))) {
          last = Date.now()
          clearTimeout(timer)
          timer = setTimeout(() => quiet.abort(), silence)
          if (stop.signal.aborted) return
          heard(message)
        }
      } catch (error) {
        why = error
      } finally {
        clearTimeout(timer)
      }
      if (stop.signal.aborted) return
      if (hurried) continue
      ended?.(why)
      // oxlint-disable-next-line no-await-in-loop
      await new Promise<void>((done) => {
        wake = done
        setTimeout(done, retry)
      })
      wake = undefined
    }
  }

  void run()
  return { stop: () => stop.abort(), hurry }
}
