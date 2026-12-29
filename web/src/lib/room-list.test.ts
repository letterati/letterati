import { expect, test } from "vitest"

import type { Room } from "@rpc/letterati/v1/rooms_pb"

import { newest } from "./room-list"

const rooms = (count: number) => Array.from({ length: count }, (_, i) => ({ id: `${i}` }) as Room)
const shown = (count: number, seen: string[] = []) =>
  newest(rooms(count), ({ id }) => seen.includes(id)).map(({ id }) => id)

test("a long group shows its newest rooms, and none that is to be seen is folded", () => {
  expect(shown(9)).toEqual(["0", "1", "2", "3", "4"])
  expect(shown(9, ["7"])).toEqual(["0", "1", "2", "3", "4", "7"])
  // A single one is shown rather than counted.
  expect(shown(6)).toHaveLength(6)
  expect(shown(7, ["6"])).toHaveLength(7)
})
