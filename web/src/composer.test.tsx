import { renderToStaticMarkup as html } from "react-dom/server"
import { expect, test, vi } from "vitest"

// What was written, as this browser keeps it.
let text = ""
let reply = ""
vi.mock("@/lib/words", () => ({
  useWords: (draft: string) => (draft.endsWith("/reply") ? reply : text),
  setWords: () => {},
  useCameBack: () => undefined,
  setCameBack: () => {},
}))
vi.mock("@/lib/look", () => ({ touch: false }))
vi.mock("@/lib/models", () => ({ useModels: () => ({}), listOf: () => [] }))
vi.mock("@/lib/uploads", () => ({ useUploads: () => [] }))
const { Composer } = await import("./composer")

const people = [
  { id: "f", name: "Ferney", hue: 20 },
  { id: "c", name: "Codex", hue: 160 },
  { id: "v", name: "Voltaire", away: true },
]
/** The box of a room where words that name nobody are for Ferney. */
function box(written: string, there = people) {
  text = written
  const page = html(
    <Composer
      draft="rooms/x"
      near={[]}
      name="Ferney"
      people={there}
      recipient="f"
      nudge={async () => {}}
      placeholder="Say something to Ferney…"
      send={() => true}
    />,
  )
  const row = /<button[^>]*aria-keyshortcuts[^>]*>/.exec(page)?.[0]
  return {
    label: /<label[^>]*>([^<]*)/.exec(page)![1],
    row: row && (/aria-label="([^"]*)"/.exec(row)?.[1] ?? "a menu"),
    hue: /<form[^>]*--lt-hue:(\d+)/.exec(page)?.[1],
  }
}

test("the box says whom the words go to, and lets one change it", () => {
  const two = people.slice(0, 2)
  expect(box("", two)).toEqual({
    label: "To Ferney",
    row: "To Ferney. Switch to Codex",
    hue: "20",
  })
  expect(box("Hello.").row).toBe("a menu")
  // One alone is nobody to choose from.
  expect(box("", people.slice(0, 1)).row).toBeUndefined()
})

test("a reply is for whoever it answers, as an @ would be", () => {
  const to = (who: string) =>
    (reply = JSON.stringify({ event: "12", by: who ? 2 : 1, who, text: "Blue.", files: [] }))
  to("c")
  expect(box("Why?")).toEqual({ label: "To Codex", row: undefined, hue: "160" })
  expect(box("@Codex, why?").label).toBe("To Codex")
  expect(box("@Ferney, why?").label).toMatch(/^To Ferney.*Codex$/)
  // One's own words, or those of somebody who is not there any more, are for nobody.
  for (const who of ["", "gone"]) {
    to(who)
    expect(box("Why?")).toMatchObject({ label: "To Ferney", row: "a menu" })
  }
  reply = ""
})

test("where the words name somebody, they say it themselves", () => {
  expect(box("Is that so, @Codex?")).toEqual({ label: "To Codex", row: undefined, hue: "160" })
  const both = box("@Ferney and @Codex: lunch")
  expect(both.label).toMatch(/^To Ferney.*Codex$/)
  expect(both.hue).toBeUndefined()
  expect(box("@everyone lunch")).toEqual({ label: "To everyone", row: undefined, hue: undefined })
  // An @ that names nobody changes nothing.
  for (const other of ["npm i @types/node", "me@codex", "@Rousseau"])
    expect(box(other)).toMatchObject({ label: "To Ferney", row: "a menu" })
})
