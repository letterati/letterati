import { expect, test } from "vitest"

import { mention, named, type Person } from "./mention"

const person = (name: string): Person => ({ id: name, name })
const people = ["Bea", "Beatrix", "Ada Byron", "伏尔泰"].map(person)

const at = (text: string) => {
  const m = mention(text, text.length, people)
  if (!m) return undefined
  return "found" in m ? m.found.map((p) => p.name) : [m.person.name, text.slice(m.end)]
}

test("an @ finds the names that begin with what follows it", () => {
  expect(at("@")).toEqual(people.map((p) => p.name))
  expect(at("Ask @be")).toEqual(["Bea", "Beatrix"])
  expect(at("问问＠伏")).toEqual(["伏尔泰"])
  expect(at("@ada b")).toEqual(["Ada Byron"])
  // The cursor is before it.
  expect(mention("Well @bea", 4, people)).toBeUndefined()
})

test("a whole name is found by what cannot belong to it", () => {
  expect(at("@bea what")).toEqual(["Bea", " what"])
  expect(at("@Beatrix, and")).toEqual(["Beatrix", ", and"])
  expect(at("@伏尔泰你怎么看")).toEqual(["伏尔泰", "你怎么看"])
  expect(at("@Beat it")).toBeUndefined()
})

test("not every @ names somebody", () => {
  for (const text of ["bea@", "write to bea@be", "@5", "2 @ 3", "@Rousseau"])
    expect(at(text)).toBeUndefined()
})

test("a name stays only where the sentence needs it", () => {
  expect(named("@bea what?", 0, 4, "Bea")).toBe("what?")
  expect(named("Ask @be about it", 4, 7, "Bea")).toBe("Ask Bea about it")
})

test("a handle names as well as the name does", () => {
  const some = [{ id: "a", name: "小满", handle: "xiaoman" }, person("Xiaoman Li"), person("Bea")]
  const of = (text: string) => {
    const m = mention(text, text.length, some)
    return m && ("found" in m ? m.found.map((p) => p.name) : [m.person.name, text.slice(m.end)])
  }
  expect(of("@Xiao")).toEqual(["小满", "Xiaoman Li"])
  expect(of("@XIAOMAN，在吗")).toEqual(["小满", "，在吗"])
  expect(of("@小满在吗")).toEqual(["小满", "在吗"])
  expect(of("@xiaomange")).toBeUndefined()
})
