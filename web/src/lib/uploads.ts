import { fromJson, type JsonValue } from "@bufbuild/protobuf"
import { useMemo } from "react"

import { FileSchema } from "@rpc/letterati/v1/conversations_pb"

import { listen } from "./core"
import { isKept, type Kept, keptOf } from "./files"
import { store } from "./store"
import { uuid } from "./uuid"
import { setWords, useWords } from "./words"

/** Why one did not arrive: it is too big, or a folder; the core's storage does
 * not work; or anything else. */
export type Failure = "big" | "folder" | "storage" | "lost"

/** A file that is to go along with what is being written. */
export interface Upload {
  key: string
  /** They stand in the order they were chosen in. */
  at: number
  name: string
  size: number
  /** How much of it is there, up to 1. */
  sent: number
  failed?: Failure
  /** Once it is there. */
  kept?: Kept
}

interface Pending extends Upload {
  draft: string
  file: File
}

/** As the core counts them. */
export const mostFiles = 10

let biggest = Infinity
listen(({ maxFileSize }) => {
  biggest = Number(maxFileSize) || Infinity
})
export const biggestFile = () => biggest

/** What is on its way, or did not arrive, whichever page it was chosen on. It
 * lasts as long as the tab: only there the file itself is at hand. What has
 * arrived is kept with the words it goes with. */
const pending = store<Pending[]>([])

const keptAs = (draft: string) => `${draft}/files`

function readKept(text: string): Upload[] {
  try {
    const found = JSON.parse(text || "[]") as { at: number; kept: Kept }[]
    return found
      .filter(({ kept }) => isKept(kept))
      .map(({ at, kept }) => {
        const { id: key, name, size } = kept
        return { key, at, name, size, sent: 1, kept }
      })
  } catch {
    return []
  }
}

/** What stays of them for another page. */
const written = (uploads: Upload[]) =>
  uploads.length > 0 ? JSON.stringify(uploads.map(({ at, kept }) => ({ at, kept }))) : ""

export function useUploads(draft: string): Upload[] {
  const kept = useWords(keptAs(draft))
  const waiting = pending.use()
  return useMemo(
    () =>
      [...readKept(kept), ...waiting.filter((u) => u.draft === draft)].toSorted(
        (a, b) => a.at - b.at,
      ),
    [kept, waiting, draft],
  )
}

/** Takes files along, and sends them to the core at once. `have` is how many
 * there are; it reports false when some would be too many. */
export function add(draft: string, have: number, files: File[], folders: File[] = []) {
  const room = Math.max(0, mostFiles - have)
  const all = [...files, ...folders]
  const now = Date.now()
  const added = all.slice(0, room).map((file, i): Pending => {
    let failed: Failure | undefined
    if (folders.includes(file)) failed = "folder"
    else if (file.size > biggest) failed = "big"
    const { name, size } = file
    return { key: uuid(), at: now + i / 100, name, size, sent: 0, failed, draft, file }
  })
  pending.set([...pending.get(), ...added])
  next()
  return all.length <= room
}

export function again(key: string) {
  change(key, { failed: undefined, sent: 0 })
  next()
}

/** What is there already the core clears away by itself. */
export function remove(draft: string, key: string) {
  pending.set(pending.get().filter((u) => u.key !== key))
  running.get(key)?.abort()
  setWords(keptAs(draft), (now) => written(readKept(now).filter((u) => u.key !== key)))
}

/** Puts files that did not go with the words back before the others. */
export const putBack = (draft: string, files: Kept[]) =>
  setWords(keptAs(draft), (now) =>
    written([...files.map((kept, at) => ({ at, kept }) as Upload), ...readKept(now)]),
  )

/** Once they have gone with the words. */
export const clear = (draft: string) => setWords(keptAs(draft), "")

const change = (key: string, to: Partial<Pending>) =>
  pending.set(pending.get().map((u) => (u.key === key ? { ...u, ...to } : u)))

const running = new Map<string, XMLHttpRequest>()
/** Over plain HTTP a browser opens six connections to one address: words and
 * pictures want some too. */
const atOnce = 2

function next() {
  for (const u of pending.get()) {
    if (running.size >= atOnce) return
    if (!u.failed && !running.has(u.key)) send(u)
  }
}

/** By XMLHttpRequest, since fetch does not tell how much has gone. */
function send({ key, draft, file }: Pending) {
  const xhr = new XMLHttpRequest()
  running.set(key, xhr)
  xhr.upload.addEventListener("progress", ({ loaded, total }) => {
    if (total > 0) change(key, { sent: loaded / total })
  })
  xhr.addEventListener("loadend", () => {
    running.delete(key)
    const it = pending.get().find((u) => u.key === key)
    if (it) arrived(it, draft, xhr)
    next()
  })
  xhr.open("POST", `/files/?name=${encodeURIComponent(file.name)}`)
  xhr.setRequestHeader("Content-Type", "application/octet-stream")
  xhr.send(file)
}

function arrived({ key, at }: Pending, draft: string, { status, responseText }: XMLHttpRequest) {
  let answer: JsonValue = null
  try {
    answer = JSON.parse(responseText) as JsonValue
  } catch {
    // Then it is lost, whatever the status.
  }
  if (status !== 200 || !answer) {
    const { code } = (answer ?? {}) as { code?: string }
    const why = { resource_exhausted: "big", unavailable: "storage" } as const
    return change(key, { failed: why[code as keyof typeof why] ?? "lost" })
  }
  const kept = keptOf(fromJson(FileSchema, answer, { ignoreUnknownFields: true }))
  setWords(keptAs(draft), (now) => written([...readKept(now), { at, kept } as Upload]))
  pending.set(pending.get().filter((u) => u.key !== key))
}
