import { expect, test } from "vitest"

import { asFile, isKept, pasted, sized } from "./files"

const clipboard = (text: string, ...names: string[]) => ({
  getData: () => text,
  files: names.map((name) => new File([], name)),
})
const names = (from: Parameters<typeof pasted>[0]) => pasted(from).map((f) => f.name)

test("a picture is pasted, but not one that came with words", () => {
  expect(names(clipboard("", "image.png"))).toEqual(["image.png"])
  expect(names(clipboard("1\t2\n3\t4", "image.png"))).toEqual([])
  expect(names(clipboard("Only words"))).toEqual([])
})

test("files are pasted, though their names come with them", () => {
  expect(names(clipboard("a.pdf\nb.png", "a.pdf", "b.png"))).toEqual(["a.pdf", "b.png"])
  expect(names(clipboard("/home/me/a.pdf\r\n", "a.pdf"))).toEqual(["a.pdf"])
})

test("many words are pasted as a file, with all that is in them", async () => {
  for (const few of ["", "Only words", "a".repeat(2000), "a\n".repeat(30), " ".repeat(3000)])
    expect(asFile(few)).toBeUndefined()
  expect(asFile("a".repeat(2001))?.size).toBe(2001)
  const log = asFile("字\r\n".repeat(31), ["pasted-text.txt", "a.png"])!
  expect(log.name).toBe("pasted-text-2.txt")
  expect(await log.text()).toBe("字\n".repeat(31))
})

test("a size is told in the unit it has", () => {
  const all = [0, 3, 1500, 45_000, 3.25 * 2 ** 20, 2 ** 30, 2 ** 41].map((n) => sized(n, "en"))
  expect(all).toEqual(["0 kB", "0.1 kB", "1.5 kB", "44 kB", "3.3 MB", "1 GB", "2,048 GB"])
})

test("only what is whole is taken for a file", () => {
  const file = { id: "a", name: "a", type: "", size: 1, width: 0, height: 0, small: false }
  expect(isKept(file)).toBe(true)
  for (const bad of [null, 1, "a", {}, { ...file, size: "1" }]) expect(isKept(bad)).toBe(false)
})
