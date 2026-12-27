import { expect, test } from "vitest"

import { shapesOnly, uncut, untagged } from "./stickers"

test("no part of a custom emoji is left where a text is cut", () => {
  const tag = '<emoji id="7">😽</emoji>'
  for (let end = 1; end < tag.length; end++)
    expect(untagged(uncut(`a ${tag} b ${tag.slice(0, end)}`)).trimEnd()).toBe("a 😽 b")
  expect(uncut("a < b")).toBe("a < b")
})

test("an animated sticker loads nothing and calls itself nothing", () => {
  const layers = [{ ty: 4, ln: "root", cl: "fixed", shapes: [{ ty: "gr", ln: "x", it: [] }] }]
  const own = {
    layers: [{ ty: 4, shapes: [{ ty: "gr", it: [] }] }],
    assets: [{ id: "a", layers: [] }],
  }
  const document = {
    layers,
    assets: [
      { id: "a", layers: [] },
      { id: "b", u: "https://example.org/", p: "x.png" },
      { id: "c", p: "/rooms/1", e: 1 },
    ],
    fonts: { list: [{ origin: 3, fPath: "https://example.org/x.js" }] },
    chars: [],
  }
  expect(shapesOnly(JSON.stringify(document))).toEqual(own)
})
