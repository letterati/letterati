import { renderToStaticMarkup as html } from "react-dom/server"
import { expect, test } from "vitest"

import { Choice } from "./choice"

const people = ["Ferney", "Cirey", "Voltaire", "Langres", "Potsdam"].map((name) => ({
  id: name.toLowerCase(),
  name,
  hue: name.length * 40,
}))
const row = (chosen?: string) =>
  html(
    <Choice
      label="Who do you want to talk to?"
      people={people}
      about="only-one"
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
  expect(row()).toContain(
    '<fieldset aria-label="Who do you want to talk to?" aria-describedby="only-one"',
  )
  expect(buttons(row())).toEqual(
    people.map(({ name }) => ({ name, on: false, size: 56, filled: false, under: name })),
  )
})

test("whoever is chosen lights up in their place", () => {
  expect(buttons(row("cirey"))).toEqual(
    people.map(({ id, name }) =>
      id === "cirey"
        ? { name, on: true, size: 100, filled: true, under: undefined }
        : { name, on: false, size: 44, filled: false, under: name },
    ),
  )
})

test("one who is chosen in another row counts as well", () => {
  expect(buttons(row("somebody else")).map((b) => b.size)).toEqual([44, 44, 44, 44, 44])
})
