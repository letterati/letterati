import { expect, test } from "vitest"

import { arrange, type Group } from "./coding-models"

const from = (provider: string, count: number) =>
  Array.from({ length: count }, (_, i) => ({
    id: `${provider}/${i}`,
    name: `Bird ${i}`,
    provider,
    efforts: [],
  }))
/** Each group by its name and the ids in it. */
const shape = (groups: Group[]) => groups.map((g) => [g.value, ...g.items.map((o) => o.id)])

test("a few models stand there as they are", () => {
  const few = from("", 3)
  expect(shape(arrange(few, { lately: ["/1"] }))).toEqual([["from ", "/0", "/1", "/2"]])
  expect(arrange([], { lately: ["/1"] })).toEqual([])
})

test("a provider with very many is one line at the end until it is pressed", () => {
  const all = [...from("openrouter", 300), ...from("zai", 2)]
  const folded = arrange(all, { lately: [] })
  expect(shape(folded)).toEqual([
    ["from zai", "zai/0", "zai/1"],
    ["folded", "folded openrouter"],
  ])
  expect(folded[1]!.items[0]).toMatchObject({ name: "OpenRouter", folded: 300 })
  const open = arrange(all, { lately: [], unfolded: ["openrouter"] })
  expect(open.map((g) => [g.label, g.items.length])).toEqual([
    ["Z.ai", 2],
    ["OpenRouter", 300],
  ])
  // Alone it has nothing to stand behind.
  expect(arrange(from("openrouter", 300), { lately: [] })[0]!.items).toHaveLength(300)
})

test("those used lately come first, unless they are in sight anyway", () => {
  const all = [...from("openrouter", 300), ...from("zai", 2)]
  const lately = ["zai/1", "openrouter/7", "gone", "openrouter/3"]
  expect(shape(arrange(all, { lately }))[0]).toEqual(["lately", "openrouter/7", "openrouter/3"])
  // Several with a few each are too many to see at once as well.
  const several = ["a", "b", "c"].flatMap((provider) => from(provider, 4))
  expect(shape(arrange(several, { lately: ["c/3"] }))[0]).toEqual(["lately", "c/3"])
})

test("one used lately does not stand among the others again", () => {
  const groups = arrange(from("", 9), { lately: ["/3"] })
  expect(shape(groups)).toEqual([
    ["lately", "/3"],
    ["from ", "/0", "/1", "/2", "/4", "/5", "/6", "/7", "/8"],
  ])
  // Coding agents that name no provider have a heading there all the same.
  expect(groups.every((g) => g.label)).toBe(true)
  const [, , folded] = arrange([...from("openrouter", 300), ...from("zai", 2)], {
    lately: ["openrouter/7"],
  })
  expect(folded!.items[0]!.folded).toBe(299)
})

test("a search looks everywhere, for each word, and folds nothing", () => {
  const all = [...from("openrouter", 300), ...from("zai", 2)]
  const find = (typed: string) => shape(arrange(all, { typed, lately: ["zai/1"] }))
  expect(find(" BIRD 299 ")).toEqual([["from openrouter", "openrouter/299"]])
  expect(find("z.ai bird 1")).toEqual([["from zai", "zai/1"]])
  expect(find("bird")[1]).toHaveLength(301)
  expect(find("owl")).toEqual([])
})
