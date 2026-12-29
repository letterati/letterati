import { expect, test } from "vitest"

import { fromHome, last, short, split, whole, within } from "./path"

test("what is typed stands behind the last slash", () => {
  expect(split("~/code/si")).toEqual({ parent: "~/code/", rest: "si" })
  expect(split("/")).toEqual({ parent: "/", rest: "" })
})

test("a path says where it is or it does not", () => {
  expect(["/", "~", "~/x", "/srv"].every(whole)).toBe(true)
  expect(["", "code", "~ferney/x", "./x"].some(whole)).toBe(false)
})

test("a file in the directory of the room needs no more than its place there", () => {
  expect(within("/srv/site", "/srv/site/src/main.go")).toBe("src/main.go")
  expect(within("/", "/etc/hosts")).toBe("etc/hosts")
  expect(within("/srv/site", "/srv/sites/x")).toBe("/srv/sites/x")
  expect(within("/srv/site", "/srv/site/")).toBe("/srv/site/")
  expect(last("/srv/site/")).toBe("site")
  expect(last("/")).toBe("/")
})

test("a path is short within the home of its user, and nowhere else", () => {
  expect(fromHome("/home/ferney/code", "ferney")).toBe("~/code")
  expect(fromHome("/home/ferney", "ferney")).toBe("~")
  expect(fromHome("/root/code", "root")).toBe("~/code")
  expect(fromHome("/home/ferneys/code", "ferney")).toBe("/home/ferneys/code")
  expect(fromHome("/home/ferney/code")).toBe("/home/ferney/code")
})

test("a long path is known by its end", () => {
  expect(short("/srv/site")).toBe("/srv/site")
  expect(short("/home/ferney/code/letters/packages/web", 20)).toBe("…/packages/web")
  expect(short(`/${"x".repeat(50)}`, 20)).toBe(`…/${"x".repeat(50)}`)
})
