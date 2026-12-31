import { createClient } from "@connectrpc/connect"
import { queryOptions, useQuery } from "@tanstack/react-query"

import { type Room, RoomService } from "@rpc/letterati/v1/rooms_pb"
import type { ArchivedStanding } from "@rpc/letterati/v1/system_pb"

import { listen, transport } from "./core"
import { queries } from "./models"
import { store } from "./store"

export const api = createClient(RoomService, transport)

/** As the core counts it. */
export const longestTopic = 80

/** Those that are not archived, the ones opened last first. Not known until the
 * core has answered. */
const rooms = store<Room[] | undefined>(undefined)
export const useRooms = rooms.use

const archived = ["rooms", "archived"]
/** Asks again what is archived, once that may have changed. */
export const refreshArchived = () => queries.invalidateQueries({ queryKey: archived })

/** What there is to see to in the archived ones. */
const standing = store<ArchivedStanding | undefined>(undefined)
export const useArchivedStanding = standing.use

const waiting = new Map<string, () => void>()
listen(({ rooms: next, archived: now }) => {
  const were = rooms.get()
  rooms.set(next)
  const was = standing.get()
  const same = (["unread", "working", "waiting"] as const).every((k) => was?.[k] === now?.[k])
  if (!same) {
    standing.set(now)
    if (was) void refreshArchived()
  }
  for (const { id } of next) {
    waiting.get(id)?.()
    waiting.delete(id)
  }
  const ids = new Set(next.map((r) => r.id))
  if (were && (were.length !== next.length || were.some((r) => !ids.has(r.id))))
    void refreshArchived()
})

/** Opens a room of that id, and waits until the page knows it. */
export async function known(id: string, open: () => Promise<unknown>) {
  await open()
  if (rooms.get()?.some((r) => r.id === id)) return
  await new Promise<void>((done) => waiting.set(id, done))
}

const theArchived = queryOptions({
  queryKey: archived,
  queryFn: async ({ signal }) => (await api.listArchived({}, { signal })).rooms,
})
export const useArchived = (options?: { enabled: boolean }) =>
  useQuery({ ...theArchived, ...options })

/** Those of some ids that there are, archived or not, by their ids. What is not known yet
 * is not among them. */
export function useFound(ids: string[]) {
  const listed = useRooms()
  const missing = !!listed && ids.some((id) => !listed.some((r) => r.id === id))
  // It is asked again once that may have changed, and not for each link that comes into sight.
  const { data } = useQuery({ ...theArchived, enabled: missing, staleTime: Infinity })
  return new Map([...(data ?? []), ...(listed ?? [])].map((r) => [r.id, r]))
}

/** One of the rooms, archived or not. Nothing until that is known, and null
 * when there is none. */
export function useRoom(id: string) {
  const listed = useRooms()
  const here = listed?.find((r) => r.id === id)
  const { data, isFetching } = useArchived({ enabled: !!listed && !here })
  const recipient = useSwitched(id)
  if (!listed) return undefined
  const room = here ?? data?.find((r) => r.id === id)
  if (room) return { room: recipient ? { ...room, recipient } : room, archived: !here }
  return isFetching ? undefined : null
}

/** Whom the user has just switched to, by the room, until the core knows. */
const switching = store<Record<string, string>>({})
export const useSwitched = (id: string): string | undefined => switching.use()[id]

/** Has the user's words in a room or a group go to another one from now on. The page
 * shows it at once, and of several in a row the last one counts. Of a group, `ask` is
 * how the page learns what the core knows by then. */
export async function speakTo(roomId: string, memberId: string, ask?: () => Promise<unknown>) {
  const waits = roomId in switching.get()
  switching.set({ ...switching.get(), [roomId]: memberId })
  if (waits) return
  /** Tells the core, and again when they have switched once more meanwhile. */
  async function tell(): Promise<string> {
    const to = switching.get()[roomId]!
    await api.setRecipient({ roomId, memberId: to })
    return to === switching.get()[roomId] ? to : tell()
  }
  try {
    const last = await tell()
    if (ask) {
      await ask()
      return
    }
    const here = rooms.get()?.some((r) => r.id === roomId)
    // Of an archived one nobody tells the page.
    if (!here) await refreshArchived()
    else rooms.set(rooms.get()?.map((r) => (r.id === roomId ? { ...r, recipient: last } : r)))
  } finally {
    const { [roomId]: _, ...others } = switching.get()
    switching.set(others)
  }
}
