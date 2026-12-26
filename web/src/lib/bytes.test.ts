import { expect, test } from "vitest"

import { legible, read, written } from "./bytes"

const bytes = (...all: number[]) => Uint8Array.from(all)

test("a name comes back as it was, whatever its bytes", () => {
  for (const one of [
    bytes(),
    bytes(0x61, 0x2f, 0x62),
    bytes(0xe6, 0x94, 0xb9, 0xf0, 0x9f, 0x8c, 0xb1),
    bytes(0x61, 0xff, 0x62),
    bytes(0xff, 0xfe, 0xe6, 0x94, 0xb9, 0xe6),
    bytes(0xf0, 0x9f, 0x8c, 0xb1, 0x80),
    bytes(0xef, 0xbb, 0xbf, 0x61),
  ])
    expect([...written(read(one))]).toEqual([...one])
})

test("what cannot be read is shown as that", () => {
  expect(legible(read(bytes(0x61, 0xff, 0x62)))).toBe("a\ufffdb")
  expect(legible(read(bytes(0xf0, 0x9f, 0x8c, 0xb1)))).toBe("🌱")
})
