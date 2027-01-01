import { expect, test, vi } from "vitest"

vi.mock("@/paraglide/runtime", () => ({ locales: ["en", "zh-Hans"] }))
vi.mock("@/paraglide/messages", () => ({
  m: {
    room_everyone: () => "everyone",
    line_removed: ({ place }: { place: string }, { locale }: { locale: string }) =>
      locale === "en" ? `${place} (removed line)` : `${place}（已删除的行）`,
  },
}))
const kept: Record<string, string> = {}
vi.mock("./words", () => ({
  setCameBack: () => {},
  setWords: (name: string, to: string | ((now: string) => string)) =>
    (kept[name] = typeof to === "string" ? to : to(kept[name] ?? "")),
}))
const { addLine, pointed, readPlaces } = await import("./places")
const { found } = await import("./aside")
const { named } = await import("./mention")

const at = (path: string, line: number, removed = false) => ({ path, line, removed })
/** What is marked in a text, as it stands there. */
const marked = (text: string, ...places: ReturnType<typeof at>[]) =>
  pointed(text, places).map(({ start, end, file }) => [
    [...text].slice(start, end).join(""),
    file!.removed,
  ])

test("a line goes below the words, and is found in them again", () => {
  kept.x = "👋 Look:"
  addLine("x", { path: "a.ts", line: 12, text: "x = `1`", removed: true })
  addLine("x", { path: "a.ts", line: 1, text: "", removed: false })
  expect(kept.x).toBe("👋 Look:\n\n> a.ts:12 (removed line)\n> `` x = `1` ``\n\n> a.ts:1\n\n")
  const places = readPlaces(kept["x/places"]!)
  expect(marked(kept.x, ...places)).toEqual([
    ["a.ts:12", true],
    ["a.ts:1", false],
  ])
})

test("only the very words of a place are one", () => {
  const now = at("a.ts", 1)
  const then = at("a.ts", 1, true)
  expect(marked("a.ts:1, a.ts:1（已删除的行）", now, then)).toEqual([
    ["a.ts:1", false],
    ["a.ts:1", true],
  ])
  for (const other of ["a.ts:12", "b/a.ts:1", "a.ts", "`a.ts:1`", "```\na.ts:1\n```"])
    expect(marked(other, now)).toEqual([])
  expect(marked("a.ts:1", then)).toEqual([])
  expect(readPlaces("{")).toEqual([])
})

test("a file after an @ names nobody, whatever its path begins with", () => {
  const people = [{ id: "c", name: "Codex" }]
  const places = [at("codex/a.ts", 0), at("codex/a", 0)]
  const text = "@codex/a.ts，@codex/a. @codex/a.tsx"
  expect(marked(text, ...places).map(([words]) => words)).toEqual(["@codex/a.ts", "@codex/a"])
  const whom = (written: string) => named(written, people, pointed(written, places)).to.length
  expect(whom("@codex/a.ts @codex/a")).toBe(0)
  expect(whom("@codex/a.ts @Codex")).toBe(1)
})

test("a place is in the tree that it names", () => {
  const trees = ["/home/a/garden", "/home/a/garden-shade"]
  expect(found(at("beds/a", 3), trees)).toMatchObject({
    tree: trees[0],
    file: "beds/a",
    line: { at: 3 },
  })
  expect(found(at(`${trees[1]}/b`, 3, true), trees)).toMatchObject({ tree: trees[1], file: "b" })
  expect(found(at("/etc/hosts", 1), trees)).toMatchObject({ tree: trees[0], file: "/etc/hosts" })
})
