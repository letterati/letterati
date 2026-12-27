import { shapesOnly } from "./stickers"

/** The core takes no animated sticker that is longer when it is unpacked. */
const longest = 2 << 20

/** Reads an animated sticker, which is a Lottie document packed with gzip. */
async function read(address: string, signal: AbortSignal) {
  const answer = await fetch(address, { signal })
  if (!answer.ok || !answer.body) throw new Error(`${answer.status}`)
  const from = answer.body.pipeThrough(new DecompressionStream("gzip")).getReader()
  const parts: Uint8Array<ArrayBuffer>[] = []
  let length = 0
  for (;;) {
    // oxlint-disable-next-line no-await-in-loop -- one part comes after another
    const { done, value } = await from.read()
    if (done) break
    length += value.length
    if (length > longest) {
      void from.cancel()
      throw new Error("too long")
    }
    parts.push(value)
  }
  return shapesOnly(await new Blob(parts).text())
}

/** Draws an animated sticker, with the player that needs no eval, which the policy of the
 * page forbids. Neither it nor the sticker is loaded before one is to be seen. */
export async function draw(
  address: string,
  container: Element,
  still: boolean,
  signal: AbortSignal,
) {
  const [{ default: lottie }, animationData] = await Promise.all([
    import("lottie-web/build/player/lottie_light"),
    read(address, signal),
  ])
  // Two in one place would clear each other away.
  signal.throwIfAborted()
  const drawn = lottie.loadAnimation({
    container,
    renderer: "svg",
    loop: !still,
    autoplay: false,
    animationData,
  })
  // Many begin with nothing to see.
  if (still) drawn.goToAndStop(Math.floor(drawn.totalFrames / 2), true)
  return drawn
}
