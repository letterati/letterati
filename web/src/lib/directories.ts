/** What the list to choose a directory from makes of what is typed in its box, and the
 * rows it has for that. */

import { split, whole } from "./path"

/** A directory on a Space. */
export interface Place {
  spaceId: string
  directory: string
}

/** Words to find a place of late by, or a path to go through, split at its last slash
 * into the directory that is listed and the part of a name behind it. */
export type Sought = { words: string } | { parent: string; part: string }

export function read(typed: string): Sought {
  const text = typed.trimStart()
  if (!whole(text)) return { words: text.trim() }
  const { parent, rest } = split(text === "~" ? "~/" : text)
  return { parent, part: rest }
}

/** A name in a directory. */
export const join = (directory: string, name: string) => `${directory.replace(/\/$/, "")}/${name}`

/** The directory that one lies in. */
export const above = (path: string) => path.slice(0, path.lastIndexOf("/")) || "/"

export type Row =
  /** The directory that is typed is there. */
  | { kind: "here"; directory: string }
  /** One up, and what the box has then. */
  | { kind: "up"; fill: string }
  | { kind: "in"; name: string; repository: boolean; fill: string }
  /** There is none of that name yet. */
  | { kind: "new"; name: string; directory: string }

/** What there is to choose in a directory, for the part of a name that is typed. Those
 * that begin with a dot are shown to who types one. What can be made comes last, so that
 * Enter behind half a name goes into the directory that begins so. */
export function rowsOf(
  { path, directories }: { path: string; directories: { name: string; repository: boolean }[] },
  { parent, part }: { parent: string; part: string },
): Row[] {
  const rows: Row[] = []
  const exact = directories.some((d) => d.name === part)
  if (!part) rows.push({ kind: "here", directory: path })
  else if (exact) rows.push({ kind: "here", directory: join(path, part) })
  if (!part && path !== "/")
    rows.push({
      kind: "up",
      fill: join(/^(~|.*\/\.\.?)\/$/.test(parent) ? above(path) : above(parent.slice(0, -1)), ""),
    })
  for (const { name, repository } of directories)
    if (
      name !== part &&
      name.toLowerCase().startsWith(part.toLowerCase()) &&
      (part.startsWith(".") || !name.startsWith("."))
    )
      rows.push({ kind: "in", name, repository, fill: `${parent}${name}/` })
  if (part && !exact && part !== "." && part !== "..")
    rows.push({ kind: "new", name: part, directory: join(path, part) })
  return rows
}

/** A path that ends with a slash, without its last part; nothing when it is no such. */
export function shorter(typed: string) {
  if (!typed.endsWith("/") || typed === "/" || typed === "~/") return undefined
  return split(typed.slice(0, -1)).parent
}
