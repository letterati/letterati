/** A name on a machine is any bytes. One that is no UTF-8 is kept as a text all the
 * same: each byte that is none becomes half of a pair of surrogates, which no text
 * has alone, so that nothing is lost on the way back. */
const strict = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true })
const writer = new TextEncoder()

function whole(bytes: Uint8Array) {
  try {
    return strict.decode(bytes)
  } catch {
    return undefined
  }
}

export function read(bytes: Uint8Array): string {
  const all = whole(bytes)
  if (all !== undefined) return all
  let text = ""
  for (let i = 0; i < bytes.length;) {
    // No character has more than four.
    let length = 1
    while (length < 4 && whole(bytes.subarray(i, i + length)) === undefined) length++
    const one = whole(bytes.subarray(i, i + length))
    text += one ?? String.fromCharCode(0xdc00 + bytes[i]!)
    i += one === undefined ? 1 : length
  }
  return text
}

/** The bytes of a text that `read` made. */
export function written(text: string): Uint8Array<ArrayBuffer> {
  const parts: Uint8Array[] = []
  for (const one of text.split(alone)) {
    const code = one.length === 1 ? one.charCodeAt(0) : 0
    parts.push(code >= 0xdc80 && code <= 0xdcff ? Uint8Array.of(code - 0xdc00) : writer.encode(one))
  }
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0))
  let at = 0
  for (const part of parts) {
    out.set(part, at)
    at += part.length
  }
  return out
}

const alone = /((?<![\ud800-\udbff])[\udc80-\udcff])/

/** It as somebody reads it. */
export const legible = (text: string) => text.replace(new RegExp(alone, "g"), "\ufffd")
