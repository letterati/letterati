import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"

import { type Room, RoomService } from "@rpc/letterati/v1/rooms_pb"

import { listen, transport } from "./core"
import { queries } from "./models"
import { store } from "./store"

export const api = createClient(RoomService, transport)

/** Those that are not archived, the latest talk first. Not known until the
 * core has answered. */
const rooms = store<Room[] | undefined>(undefined)
export const useRooms = rooms.use

const archived = ["rooms", "archived"]
/** Asks again what is archived, once that may have changed. */
export const refreshArchived = () => queries.invalidateQueries({ queryKey: archived })

const waiting = new Map<string, () => void>()
listen(({ rooms: next }) => {
  const were = rooms.get()
  rooms.set(next)
  for (const { id } of next) {
    waiting.get(id)?.()
    waiting.delete(id)
  }
  const ids = new Set(next.map((r) => r.id))
  if (were && (were.length !== next.length || were.some((r) => !ids.has(r.id))))
    void refreshArchived()
})

/** Opens a room, and waits until the page knows it. */
export async function open(request: Parameters<typeof api.open>[0] & { id: string }) {
  await api.open(request)
  if (rooms.get()?.some((r) => r.id === request.id)) return
  await new Promise<void>((done) => waiting.set(request.id, done))
}

export const useArchived = (options?: { enabled: boolean }) =>
  useQuery({
    queryKey: archived,
    queryFn: async ({ signal }) => (await api.listArchived({}, { signal })).rooms,
    ...options,
  })

/** One of the rooms, archived or not. Nothing until that is known, and null
 * when there is none. */
export function useRoom(id: string) {
  const listed = useRooms()
  const here = listed?.find((r) => r.id === id)
  const { data, isFetching } = useArchived({ enabled: !!listed && !here })
  if (!listed) return undefined
  const room = here ?? data?.find((r) => r.id === id)
  if (room) return { room, archived: !here }
  return isFetching ? undefined : null
}

/** Shows a room's words as read before the core has said so: they were never
 * news on this page. */
export const showRoomRead = (id: string) =>
  rooms.set(rooms.get()?.map((r) => (r.id === id ? { ...r, unread: 0 } : r)))
