import type { Room, RoomPlace } from "@rpc/letterati/v1/rooms_pb"

/** The rooms whose work is done in the same directory of the same Space. */
export interface Directory {
  /** No other has the same. */
  key: string
  /** Empty when the Space was deleted. */
  spaceId: string
  path: string
  /** The last part of the path and the Space, or more of the path where another
   * directory would be called the same. */
  name: string
  rooms: Room[]
}

const parts = (path: string) => path.split("/").filter(Boolean)
const keyOf = ({ spaceId, spaceName, directory }: RoomPlace) =>
  `${spaceId || spaceName}:/${parts(directory).join("/")}`

function named(place: RoomPlace, all: RoomPlace[]) {
  const whole = parts(place.directory)
  const by = ({ directory, spaceName }: RoomPlace, count: number) =>
    `${parts(directory).slice(-count).join("/") || "/"} · ${spaceName}`
  const others = all.filter((o) => keyOf(o) !== keyOf(place))
  let count = 1
  while (count < whole.length && others.some((o) => by(o, count) === by(place, count))) count++
  return by(place, count)
}

const short = ({ directory }: RoomPlace) => parts(directory).at(-1) ?? "/"

/** The directories that some rooms are in, those with the most rooms first, and which one
 * each room is in. A Space is named only where the directory does not tell two apart. */
export function placesOf(rooms: Room[]) {
  const groups = Map.groupBy(
    rooms.filter((r) => r.place),
    (r) => keyOf(r.place!),
  )
  const all = [...groups.values()].map(([first]) => first!.place!)
  const places = [...groups]
    .map(([key, there]) => {
      const place = there[0]!.place!
      const alone = all.filter((one) => short(one) === short(place)).length === 1
      return {
        key,
        name: alone ? short(place) : named(place, all),
        whole: `${place.spaceName}\n${place.directory}`,
        rooms: there,
      }
    })
    .toSorted((a, b) => b.rooms.length - a.rooms.length)
  return {
    places,
    of: new Map(places.flatMap((place) => place.rooms.map((r) => [r.id, place] as const))),
  }
}

/** The rooms as the list shows them, each in one place and all in the order they come
 * in: a directory stands where the first of its rooms does. */
export function listed(rooms: Room[]) {
  const others = rooms.filter((r) => !r.pinned)
  const groups = Map.groupBy(
    others.filter((r) => r.place),
    (r) => keyOf(r.place!),
  )
  const places = [...groups.values()].map(([first]) => first!.place!)
  const directories = [...groups].map(([key, there]): Directory => {
    const place = there[0]!.place!
    const { spaceId, directory: path } = place
    return { key, spaceId, path, name: named(place, places), rooms: there }
  })
  return {
    pinned: rooms.filter((r) => r.pinned),
    loose: others.filter((r) => !r.place),
    directories,
  }
}

/** How many rooms of a group are shown before the others are folded. */
const several = 5

/** The rooms of a group that are shown while it is short, in the order they come in: the
 * newest, and whichever else is to be seen. A line in the place of a single room would
 * save nothing. */
export function newest(rooms: Room[], seen: (room: Room) => boolean) {
  const shown = rooms.filter((room, i) => i < several || seen(room))
  return rooms.length - shown.length > 1 ? shown : rooms
}
