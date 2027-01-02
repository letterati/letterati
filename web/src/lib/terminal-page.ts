/** The page of one terminal is a document of its own (terminal.html), since only there
 * may WebAssembly run. These are the way to it, and what it and the pane that frames it
 * say to each other. */

import { vendors } from "./vendors"

/** What the user does with a coding agent in a terminal that is there for that, by what
 * the agent is called in `vendors`. */
export interface Task {
  what: "install" | "signin"
  vendor: string
}

/** What a terminal belongs to: a room, which may have several, or a Space, which has one
 * of its own, and one for each task. */
export type Place = { room: string; id: string } | { space: string; task?: Task }

export interface Target {
  place: Place
  /** Within the pane, which has the rest: no name, no way back, no end. */
  embed: boolean
  /** Opened from the pane in a tab of its own: it takes the terminal over from there. */
  take: boolean
  /** Where the user came from, a path here. */
  back: string
  /** Where that of a Space begins, if there is none yet. */
  directory?: string
}

export function hrefOf(room: string, id: string, back?: string) {
  const how = new URLSearchParams(back === undefined ? { embed: "1" } : { take: "1", back })
  return `/terminal/rooms/${encodeURIComponent(room)}/${encodeURIComponent(id)}?${how}`
}

/** That of a Space, or the one there for a task. Without `back` it is for a pane, and with
 * `take` for a tab that is opened from there. */
export function hrefOfSpace(
  space: string,
  {
    task,
    back,
    take,
    directory,
  }: { task?: Task; back?: string; take?: boolean; directory?: string },
) {
  const how = new URLSearchParams({
    ...(task && { [task.what]: task.vendor }),
    ...(directory && { directory }),
    ...(take && { take: "1" }),
    ...(back === undefined ? { embed: "1" } : { back }),
  })
  return `/terminal/spaces/${encodeURIComponent(space)}?${how}`
}

const uuid = "[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}"
const address = new RegExp(`^/terminal/(?:rooms/(${uuid})/(${uuid})|spaces/(${uuid}))/?$`)

/** What such an address names; nothing when it is none. */
export function targetOf(href: string): Target | undefined {
  const { pathname, searchParams, origin } = new URL(href)
  const [, room, id, space] = address.exec(pathname) ?? []
  const [task] = (["install", "signin"] as const).flatMap((what) => {
    const vendor = searchParams.get(what)
    return vendor === null ? [] : [{ what, vendor }]
  })
  if (task && !Object.hasOwn(vendors, task.vendor)) return undefined
  const place = room && id ? { room, id } : space ? { space, task } : undefined
  if (!place) return undefined
  return {
    place,
    embed: searchParams.get("embed") === "1",
    take: searchParams.get("take") === "1",
    back: ownPath(searchParams.get("back") ?? "", origin),
    directory: searchParams.get("directory") || undefined,
  }
}

/** A path of these pages, or "/" for anything else: somebody else may have written the
 * address. */
export function ownPath(path: string, origin: string) {
  if (!path.startsWith("/") || !URL.canParse(path, origin)) return "/"
  const url = new URL(path, origin)
  return url.origin === origin ? url.pathname + url.search + url.hash : "/"
}

/** What the page of a terminal tells the pane. */
export interface Told {
  /** The id of the terminal. */
  terminal: string
  /** It is over, or runs again. */
  over?: boolean
  /** What there was to do there is done. */
  done?: boolean
  /** The keys that open and shut the pane were pressed there. */
  toggle?: boolean
  /** The user did something there with their hands. */
  used?: boolean
}

export function told(data: unknown): Told | undefined {
  if (typeof data !== "object" || data === null) return undefined
  const { terminal, over, done, toggle, used } = data as Record<string, unknown>
  if (typeof terminal !== "string") return undefined
  return {
    terminal,
    over: typeof over === "boolean" ? over : undefined,
    done: done === true,
    toggle: toggle === true,
    used: used === true,
  }
}

/** What the pane asks of the page: that all there is smaller or larger. */
export const zoomOf = (data: unknown) => {
  const by = typeof data === "object" && data !== null && (data as Record<string, unknown>).zoom
  return by === 1 || by === -1 ? by : undefined
}

/** Ctrl + `, which opens and shuts the terminals of a room. */
export const isToggle = ({
  key,
  code,
  ctrlKey,
  metaKey,
  altKey,
}: Pick<KeyboardEvent, "key" | "code" | "ctrlKey" | "metaKey" | "altKey">) =>
  ctrlKey && !metaKey && !altKey && (key === "`" || code === "Backquote")
