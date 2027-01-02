import { expect, test } from "vitest"

import { read, rowsOf, shorter } from "./directories"

const names = (...all: string[]) => all.map((name) => ({ name, repository: name === "site" }))
const code = { path: "/home/ada/code", directories: names("site", "Sitemap", "notes", ".old") }
const rows = (typed: string, listing = code) => {
  const sought = read(typed)
  if ("words" in sought) throw new Error("no path")
  return rowsOf(listing, sought).map((r) => `${r.kind} ${"fill" in r ? r.fill : r.directory}`)
}

test("words look for a place of late, and a path goes through a machine", () => {
  expect(read(" green house ")).toEqual({ words: "green house" })
  expect(read("~")).toEqual({ parent: "~/", part: "" })
  expect(read("~/code/si")).toEqual({ parent: "~/code/", part: "si" })
  expect(read("/srv")).toEqual({ parent: "/", part: "srv" })
})

test("a directory is chosen only where it is there, and made only by its whole name", () => {
  expect(rows("~/code/")).toEqual([
    "here /home/ada/code",
    "up ~/",
    "in ~/code/site/",
    "in ~/code/Sitemap/",
    "in ~/code/notes/",
  ])
  expect(rows("~/code/si")).toEqual([
    "in ~/code/site/",
    "in ~/code/Sitemap/",
    "new /home/ada/code/si",
  ])
  expect(rows("~/code/site")).toEqual(["here /home/ada/code/site", "in ~/code/Sitemap/"])
  expect(rows("~/code/.")).toEqual(["in ~/code/.old/"])
  expect(rows("~/code/..")).toEqual([])
})

test("one goes up as far as there is something above", () => {
  const empty = { directories: [] }
  expect(rows("~/", { path: "/home/ada", ...empty })[1]).toBe("up /home/")
  expect(rows("/srv/", { path: "/srv", ...empty })[1]).toBe("up /")
  expect(rows("~/code/../", { path: "/home/ada", ...empty })[1]).toBe("up /home/")
  expect(rows("/", { path: "/", ...empty })).toEqual(["here /"])
  expect(shorter("~/code/site/")).toBe("~/code/")
  expect(shorter("~/")).toBeUndefined()
  expect(shorter("~/code")).toBeUndefined()
})
