import { expect, test, vi } from "vitest"

vi.stubGlobal("localStorage", { getItem: () => null, setItem: () => {} })
const { besides, fitting, narrowest, readKept, toggled } = await import("./aside")

test("what is broken leaves the pane closed", () => {
  for (const kept of [null, "null", "x", "1", '{"open":"yes","width":"wide"}'])
    expect(readKept(kept)).toEqual({ open: false, width: undefined })
  expect(readKept('{"open":true,"width":500}')).toEqual({ open: true, width: 500 })
})

test("the conversation stays readable, however wide the pane was made", () => {
  expect(fitting(1024)).toBe(451)
  expect(fitting(2400)).toBe(620)
  expect(fitting(1000, 5000)).toBe(1000 - besides)
  expect(fitting(1000, 10)).toBe(narrowest)
})

test("what is pressed twice is as it was", () => {
  expect(toggled(["a"], "b")).toEqual(["a", "b"])
  expect(toggled(["a", "b"], "a")).toEqual(["b"])
})
