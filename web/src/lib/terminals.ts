import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { queryOptions, useQuery } from "@tanstack/react-query"

import {
  type Terminal as Told,
  TerminalService,
  TerminalState as State,
} from "@rpc/letterati/v1/terminals_pb"

import { read, written } from "./bytes"
import { listen, transport } from "./core"
import { queries } from "./models"
import { last } from "./path"
import { visit } from "./preference"

const api = createClient(TerminalService, transport)

export { State }

export type Terminal = Pick<Told, "id" | "state"> & {
  /** Where it began, as `bytes` makes a text; empty while the machine cannot be asked. */
  directory: string
}

const queryKey = ["terminals"]
export const refresh = () => queries.invalidateQueries({ queryKey })

/** The core says that something about the Spaces changed, and so does what opens and
 * ends there. */
let known: bigint | undefined
listen(({ spaces }) => {
  if (spaces === known) return
  known = spaces
  void refresh()
})

const listed = (room: string) =>
  queryOptions({
    queryKey: [...queryKey, room],
    queryFn: async ({ signal }) =>
      (await api.listTerminals({ place: { roomId: room } }, { signal })).terminals.map(
        ({ id, state, directory }): Terminal => ({ id, state, directory: read(directory) }),
      ),
  })

export const useTerminals = (room: string, enabled: boolean) =>
  useQuery({ ...listed(room), enabled })

/** Where the shell is in the terminal that a Space has of its own, as far as it has one that
 * runs. It is asked anew each time that somebody wants to know. */
export function useShell(space: string, enabled: boolean) {
  const { data } = useQuery({
    queryKey: [...queryKey, "shell", space],
    queryFn: async ({ signal }) => {
      const { terminals } = await api.listTerminals({ place: { spaceId: space } }, { signal })
      return new TextDecoder().decode(terminals[0]?.now)
    },
    enabled,
    staleTime: 0,
    gcTime: 0,
  })
  return enabled ? data : undefined
}

/** It may still run. */
export const isAlive = ({ state }: Pick<Terminal, "state">) =>
  state === State.RUNNING || state === State.AWAY

/** How many may still run in a room at this moment. Where nobody may work there any more
 * there are none: they end with that. */
export async function countAlive(room: string) {
  try {
    return (await queries.fetchQuery({ ...listed(room), staleTime: 0 })).filter(isAlive).length
  } catch (error) {
    const { code } = ConnectError.from(error)
    if (code === Code.NotFound || code === Code.FailedPrecondition) return 0
    throw error
  }
}

/** The size that one begins with. The page that shows it tells its own at once. */
const size = { columns: 80, rows: 24 }

export async function open(room: string, directory?: string) {
  const { terminal } = await api.openTerminal({
    place: { roomId: room },
    directory: written(directory ?? ""),
    ...size,
  })
  await refresh()
  return terminal!.id
}

export async function end(room: string, id: string) {
  await api.endTerminal({ place: { roomId: room }, id })
  await refresh()
}

/** Names each by the last part of where it began, and further ones of the same directory
 * with a number. */
export function namesOf(terminals: readonly Pick<Terminal, "id" | "directory">[], none: string) {
  const seen = new Map<string, number>()
  return new Map(
    terminals.map(({ id, directory }): [string, string] => {
      const n = (seen.get(directory) ?? 0) + 1
      seen.set(directory, n)
      const name = directory ? last(directory) : none
      return [id, n > 1 ? `${name} ${n}` : name]
    }),
  )
}

/** Where the coding agent works now, when the terminal that is shown did not begin there
 * and none of the others did. */
export function movedTo(
  recent: string | undefined,
  shown: Pick<Terminal, "directory"> | undefined,
  terminals: readonly Pick<Terminal, "directory">[],
) {
  if (!recent || !shown?.directory || terminals.some((t) => t.directory === recent))
    return undefined
  return recent
}

/** What is shown of the terminals of a room. */
interface Shown {
  /** The one that was chosen; the newest before. */
  id?: string
  /** Where the coding agent went, once the user has put that away. */
  dismissed?: string
}
const views = visit<Shown>("letterati.terminals")
export const useShown = (room: string) => views.use()[room] ?? {}
export const show = (room: string, to: Shown) => views.set(room, { ...views.get()[room], ...to })
