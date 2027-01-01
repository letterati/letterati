import { expect, test } from "vitest"

import { isBlank, readDrafts, readOld, settle } from "./draft"

const words = { text: "", sign: "", place: "", about: "" }
const ferney = { ...words, name: "Ferney" }
const voltaire = { ...words, name: "Voltaire" }
const agent = (id: string, awake = false, name = "Ferney") => ({ id, name, awake })

test("drafts from another version, or broken ones, are read as far as they go", () => {
  const model = { provider: "openai", model: "m-1" }
  expect(
    readDrafts(
      JSON.stringify({
        next: "b",
        letters: {
          a: { name: "Ferney", text: 7, face: "x" },
          b: { model, machine: "ssh", space: "s" },
          // Once it was only whether there is one.
          c: { model: 1, machine: true, space: 2 },
          d: 1,
        },
      }),
    ),
  ).toEqual({
    next: "b",
    letters: {
      a: ferney,
      b: { ...words, name: "", model, machine: "ssh", space: "s" },
      c: { ...words, name: "" },
    },
  })
  for (const kept of [null, "null", "{", "[]", '"x"', '{"next":1,"letters":2}']) {
    const { next, letters } = readDrafts(kept)
    expect(next).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
    expect(letters).toEqual({})
  }
})

test("the one letter from before there were several gets an id", () => {
  const now = { next: "n", letters: {} }
  const old = readOld('{"name":"Ferney"}')
  expect(readOld(null)).toBeUndefined()
  expect(settle(now, [], old)).toEqual({ next: "n", letters: { n: ferney } })
  // It came back to the only agent there was, perhaps with another name since.
  expect(settle(now, [agent("a", false, "Voltaire")], old).letters).toEqual({ a: ferney })
  // Somebody has read it.
  expect(settle(now, [agent("a", true)], old).letters).toEqual({})
  // Another was woken from another browser, and this one was never sent.
  expect(settle(now, [agent("a", true, "Voltaire")], old).letters).toEqual({ n: ferney })
})

test("a letter that is sent makes room for the next", () => {
  const now = { next: "a", letters: { a: ferney } }
  expect(settle(now, [])).toBe(now)
  const sent = settle(now, [agent("a")])
  expect(sent.letters).toEqual({ a: ferney })
  expect(sent.next).not.toBe("a")
  expect(settle(sent, [agent("a")])).toBe(sent)
  expect(settle(sent, [agent("a", true)])).toEqual({ next: sent.next, letters: {} })
})

test("the words of a letter that was taken back are for the next, if that has none", () => {
  expect(settle({ next: "n", letters: { a: ferney } }, [])).toEqual({
    next: "n",
    letters: { n: ferney },
  })
  expect(settle({ next: "n", letters: { a: ferney, n: voltaire } }, []).letters).toEqual({
    n: voltaire,
  })
})

test("a signature alone is something written", () => {
  expect(isBlank(undefined)).toBe(true)
  expect(isBlank({ ...words, name: " " })).toBe(true)
  expect(isBlank({ ...words, name: "", sign: "Kim" })).toBe(false)
})
