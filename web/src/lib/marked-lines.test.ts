import { expect, test } from "vitest"

import { goesOn, pieces, signed, spoken } from "./marked-lines"
import { counted, placed } from "./marks"

/** What is shown of a text, put together again. */
const shown = (text: string) =>
  signed(text)
    .map((block) => {
      expect(text.slice(block.at, block.at + block.text.length)).toBe(block.text)
      const words = pieces(block, [])
        .map((one) => one.text)
        .join("")
      return (block.sign ?? "") + (block.code ? block.text : words)
    })
    .join("\n")

test("nothing of what was typed is taken out for how it looks", () => {
  const typed =
    "So:\n\n> Move `it`?\n>\n> All?\n\nNo.\n1. First\n  - then\n10) last\n\n```ts\n> a\n\n- b\n```\nEnd\n"
  expect(shown(typed)).toBe(typed)
  const lines = signed(typed)
  expect(lines.flatMap(({ sign }) => sign ?? [])).toEqual(["> ", ">", "> ", "1. ", "  - ", "10) "])
  expect(lines.filter((l) => l.code).map((l) => l.text)).toEqual(["```ts\n> a\n\n- b\n```"])
  for (const plain of [
    "  a\n\n\nb ",
    ">_<",
    ">>> HEAD",
    "-1",
    "---",
    "1.5 litres",
    "- ",
    "```\na",
    "",
  ])
    expect(signed(plain)).toEqual([{ text: plain, at: 0 }])
})

const code = (text: string) =>
  pieces({ text, at: 0 }, []).flatMap((one) => (one.is === "code" ? one.text : []))

test("code stands between as many backticks as it begins with, on one line", () => {
  expect(code("Is `a` or ``b`c`` right, `d?")).toEqual(["`a`", "``b`c``"])
  expect(code("`` and ` a\nb `")).toEqual([])
  expect(spoken("@a `@b`\n> @c\n```\n@d\n```\n@e").replaceAll(/\s/g, "")).toBe("@a@e")
})

test("a name is where it was found, also behind an emoji", () => {
  const text = "👋 @Ada, `x`\n- @Ada"
  const marks = counted(text, [
    { start: 3, end: 7, who: "a" },
    { start: 15, end: 19, who: "a" },
  ])
  expect(marks[0]).toEqual({ start: 2, end: 6, who: "a" })
  const names = placed(text, [...marks, { start: 90, end: 94 }])
  const found = signed(text).flatMap((block) => pieces(block, names))
  expect(found.filter((one) => one.is === "name").map((one) => one.text)).toEqual(["@Ada", "@Ada"])
})

/** With the cursor at the bar. */
const then = (written: string) => {
  const at = written.indexOf("|")
  const text = written.replace("|", "")
  const next = goesOn(text, at, at)
  return next && `${text.slice(0, next.from)}${next.put}|${text.slice(next.to)}`
}

test("another line goes on with a quote or a list, and ends it where nothing was written", () => {
  expect(then("> a|")).toBe("> a\n> |")
  expect(then("x\n  - a|b\ny")).toBe("x\n  - a\n  - |b\ny")
  expect(then("9. a|")).toBe("9. a\n10. |")
  expect(then("- a\n- |\nb")).toBe("- a\n|\nb")
  expect(then("> a\n> |")).toBe("> a\n|")
  for (const only of ["a|", "|- a", "-| a", "5 pears|", "-1|", "```\n- a|", ">_<|"])
    expect(then(only)).toBeUndefined()
})
