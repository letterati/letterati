import { renderToStaticMarkup as html } from "react-dom/server"
import { expect, test } from "vitest"

import { Choice } from "./choice"

const people = ["Ferney", "Cirey", "Voltaire", "Langres", "Potsdam"].map((name) => ({
  id: name.toLowerCase(),
  name,
  hue: name.length * 40,
}))
const row = (...chosen: string[]) =>
  html(
    <Choice
      label="Who should come?"
      people={people}
      chosen={chosen}
      portrait={() => ({ current: null })}
      choose={() => {}}
    />,
  )
/** What there is to press: its name, whether it is chosen, how large and how
 * the portrait is, and the name written under it. */
const buttons = (out: string) =>
  [...out.matchAll(/<button.*?<\/button>/g)].map(([one]) => ({
    name: /aria-label="([^"]*)"/.exec(one)![1],
    on: /aria-pressed="([^"]*)"/.exec(one)![1] === "true",
    size: Number(/width:(\d+)px/.exec(one)![1]),
    filled: one.includes("lt-seal--filled"),
    under: /class="caption[^>]*>([^<]*)</.exec(one)?.[1],
  }))

test("while nobody is chosen all are alike, with their names under them", () => {
  expect(row()).toContain('<fieldset aria-label="Who should come?"')
  expect(buttons(row())).toEqual(
    people.map(({ name }) => ({ name, on: false, size: 56, filled: false, under: name })),
  )
})

test.each([
  [["cirey"], 100],
  [["voltaire", "cirey"], 84],
  [["voltaire", "cirey", "ferney"], 72],
  [["langres", "voltaire", "cirey", "ferney"], 60],
  [["potsdam", "langres", "voltaire", "cirey", "ferney"], 60],
])("whoever is chosen lights up in their place: %j", (chosen, size) => {
  expect(buttons(row(...chosen))).toEqual(
    people.map(({ id, name }) =>
      chosen.includes(id)
        ? { name, on: true, size, filled: true, under: undefined }
        : { name, on: false, size: 44, filled: false, under: name },
    ),
  )
})

test("those chosen in another row count as well", () => {
  expect(buttons(row("cirey", "somebody else")).map((b) => b.size)).toEqual([44, 84, 44, 44, 44])
})

test("whoever cannot come is dimmed and can still be pressed", () => {
  const page = html(
    <Choice
      label="Or a coding agent"
      people={[{ id: "codex", name: "Codex", hue: 160, mark: <svg /> }, people[0]!]}
      chosen={["ferney"]}
      barred={(id) => id === "codex"}
      portrait={() => ({ current: null })}
      choose={() => {}}
    />,
  )
  const [codex, ferney] = page.match(/<button.*?<\/button>/g)!
  expect(codex).toContain('aria-disabled="true"')
  expect(codex).not.toContain(" disabled")
  expect(codex).toContain("opacity-45")
  expect(codex).toContain("<svg")
  expect(ferney).not.toContain("aria-disabled")
  expect(ferney).not.toContain("opacity-45")
})
