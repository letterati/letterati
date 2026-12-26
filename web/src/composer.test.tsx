import { renderToStaticMarkup as html } from "react-dom/server"
import { expect, test, vi } from "vitest"

// Whom the words were chosen for, as this browser keeps it.
let chosen: string[] = []
vi.mock("@/lib/words", () => ({
  useWords: () => "",
  useChosen: () => chosen,
  setWords: () => {},
  setChosen: () => {},
}))
vi.mock("@/lib/look", () => ({ touch: false }))
vi.mock("@/lib/models", () => ({ useModels: () => ({}), listOf: () => [] }))
vi.mock("@/lib/uploads", () => ({ useUploads: () => [] }))
const { Composer } = await import("./composer")

const people = [
  { id: "f", name: "Ferney" },
  { id: "c", name: "Codex" },
]
/** The box of a room where unnamed words are for Ferney. */
function box(...to: string[]) {
  chosen = to
  const page = html(
    <Composer
      draft="rooms/x"
      near={[]}
      name="Ferney"
      people={people}
      shown
      placeholder="Say something to Ferney…"
      send={() => true}
    />,
  )
  return {
    label: /<label class="([^"]*)"[^>]*>([^<]*)/.exec(page)!.slice(1),
    placeholder: /placeholder="([^"]*)"/.exec(page)![1],
    back: page.includes("To Ferney instead"),
  }
}

test("the box says whom the words are for, though nobody is named", () => {
  expect(box()).toEqual({
    label: ["label", "To Ferney"],
    placeholder: "Say something to Ferney…",
    back: false,
  })
})

test("named ones hear it instead, and one can go back", () => {
  expect(box("c")).toEqual({
    label: ["label", "To Codex"],
    placeholder: "Say something to Codex…",
    back: true,
  })
  expect(box("f", "c").label[1]).toMatch(/^To Ferney.*Codex$/)
  expect(box("f", "c").back).toBe(true)
  // It would be the same.
  expect(box("f").back).toBe(false)
  // Whoever is not there any more is not named.
  expect(box("gone").label[1]).toBe("To Ferney")
})
