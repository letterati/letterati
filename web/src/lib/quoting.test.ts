import { expect, test, vi } from "vitest"

vi.mock("@/paraglide/runtime", () => ({ locales: ["en"] }))
vi.mock("@/paraglide/messages", () => ({ m: { room_everyone: () => "everyone" } }))
let text = ""
vi.mock("./words", () => ({
  setCameBack: () => {},
  setWords: (_: string, to: (now: string) => string) => (text = to(text)),
}))
const { named } = await import("./mention")
const { signed } = await import("./marked-lines")
const { addQuote } = await import("./quoting")

const people = ["Ada", "Bea"].map((name) => ({ id: name, name }))
const to = (written: string) => named(written, people).to.map((p) => p.id)

test("several passages are quoted, each with what there is to say to it", () => {
  text = ""
  addQuote("x", "Move the old data?\r\n\r\n\r\nAll of it.\n")
  text += "No."
  addQuote("x", "Keep the interface?")
  text += "One version."
  expect(text).toBe(
    "> Move the old data?\n>\n> All of it.\n\nNo.\n\n> Keep the interface?\n\nOne version.",
  )
})

test("whoever is quoted hears it, and nobody whom only the quote names", () => {
  text = ""
  addQuote("x", "Shall @Bea do it?", people[0], people)
  expect(to(text)).toEqual(["Ada"])
  // A quote and a name are not a name alone, which would only nudge.
  expect(named(text, people).bare).toBe(false)
  addQuote("x", "Or I?", people[0], people)
  expect(text.match(/@Ada/g)).toHaveLength(1)
  addQuote("x", "Not I.", people[1], people)
  expect(to(text)).toEqual(["Ada", "Bea"])
})

test("nothing of what was typed is taken out for how it looks", () => {
  const typed = "So:\n\n> Move it?\n>\n> All?\n\nNo.\n1. First\n  - then\n10) last\n"
  const lines = signed(typed)
  expect(lines.map(({ sign = "", text: rest }) => sign + rest).join("\n")).toBe(typed)
  expect(lines.flatMap(({ sign }) => sign ?? [])).toEqual(["> ", ">", "> ", "1. ", "  - ", "10) "])
  for (const plain of ["  a\n\n\nb ", ">_<", ">>> HEAD", "-1", "---", "1.5 litres", "- "])
    expect(signed(plain)).toEqual([{ text: plain }])
})
