import { expect, test } from "vitest"

import { address, size } from "./place"

test("an address says the port only when it is another than usual", () => {
  const place = { user: "ada", host: "box.example", port: 22 }
  expect(address(place)).toBe("ada@box.example")
  expect(address({ ...place, port: 2222 })).toBe("ada@box.example:2222")
  expect(address({ ...place, host: "::1", port: 2222 })).toBe("ada@[::1]:2222")
  expect(address({ ...place, host: "::1" })).toBe("ada@::1")
})

test("a disk's size has the unit that suits it", () => {
  expect(size(0n, "en")).toBe("0 MB")
  expect(size(8_240_000_000n, "en")).toBe("8.2 GB")
  expect(size(512_110_190_592n, "en")).toBe("512 GB")
  expect(size(2_000_398_934_016n, "en")).toBe("2 TB")
  expect(size(20_000_000_000_000_000n, "en")).toBe("20,000 TB")
})
