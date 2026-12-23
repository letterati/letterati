/** The core says something every 15 seconds on every stream; a laptop that
 * slept keeps a dead connection open without an error, so silence counts as
 * one. */
const silence = 40_000
const retry = 3_000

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
  let hurry: (() => void) | undefined

  async function run() {
    while (!stop.signal.aborted) {
      const quiet = new AbortController()
      let timer = setTimeout(() => quiet.abort(), silence)
      let why: unknown
      try {
        // oxlint-disable-next-line no-await-in-loop -- one connection at a time
        for await (const message of open(AbortSignal.any([stop.signal, quiet.signal]))) {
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
      ended?.(why)
      // oxlint-disable-next-line no-await-in-loop
      await new Promise<void>((done) => {
        hurry = done
        setTimeout(done, retry)
      })
    }
  }

  void run()
  return { stop: () => stop.abort(), hurry: () => hurry?.() }
}
