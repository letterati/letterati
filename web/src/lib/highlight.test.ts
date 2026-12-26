import { expect, test } from "vitest"

import { linesOf, rowsOf } from "./diff"
import { grammarOf, highlight } from "./highlight"

const keyword = "font-bold text-code-keyword"
const comment = "text-muted-foreground"

test("a language is known by the name of a file and by the fence of a block", () => {
  for (const [name, as] of [
    ["web/src/main.TSX", "tsx"],
    ["deploy/Dockerfile", "docker"],
    ["go", "golang"],
    ["ts:src/a.ts", "ts"],
    ["js{1,3}", "js"],
    [".env", "dotenv"],
  ] as const) {
    expect(grammarOf(name), name).toBeDefined()
    expect(grammarOf(name), name).toBe(grammarOf(as))
  }
  for (const name of ["notes.txt", "LICENSE", "constructor", "", "go/", "a.go.bak"])
    expect(grammarOf(name), name).toBeUndefined()
})

test.each(
  "sh c css diff docker env go graphql hcl html ini java js json kt make md nginx php proto py rs scss sql swift toml tsx ts xml yaml".split(
    " ",
  ),
)("%s is read without WebAssembly, and no character is lost", async (name) => {
  const rows = linesOf("a = \"b\" // c\n# d\n<e f='g'>\n\n  h: 1\n")
  const [part] = (await highlight(rows, name))!
  expect(part?.map((line) => line.map((p) => p.text).join(""))).toEqual(rows.map((r) => r.text))
})

test("a comment goes on from one part to the next", async () => {
  const parts = (await highlight(linesOf(`/*\n${"x\n".repeat(200)}*/\nfunc main() {}\n`), "a.go"))!
  expect(parts.map((p) => p.length)).toEqual([150, 53])
  expect(parts[1]![0]).toEqual([{ text: "x", look: comment }])
  expect(parts[1]!.at(-1)![0]).toEqual({ text: "func", look: keyword })
})

test("the two files of a diff are read apart, and each piece of it anew", async () => {
  const rows = rowsOf(
    "@@ -1,3 +1,2 @@\n-/* was\n-func */\n+// is\n func a() {}\n@@ -9,1 +8,2 @@\n+/* open\n x\n@@ -20 +20 @@\n func b() {}\n\\ No newline at end of file\n",
  )
  const [part] = (await highlight(rows, "a.go"))!
  const first = (n: number) => part![n]![0]?.look
  expect(rows.map(({ sign }, n) => [sign, first(n)])).toEqual([
    ["-", comment],
    ["-", comment],
    ["+", comment],
    [" ", keyword],
    ["@", undefined],
    ["+", comment],
    [" ", comment],
    ["@", undefined],
    [" ", keyword],
    ["\\", undefined],
  ])
})

test("a line that is too long stays plain, and so does an unknown language", async () => {
  const wide = `var a = "${"x".repeat(2000)}"`
  const [part] = (await highlight(linesOf(`${wide}\nvar b = 1\n`), "a.go"))!
  expect(part![0]).toEqual([{ text: wide, look: undefined }])
  expect(part![1]![0]).toEqual({ text: "var", look: keyword })
  expect(await highlight(linesOf("a"), "notes.txt")).toBeUndefined()
})

test("in JSON the keys are told from what they hold", async () => {
  const [part] = (await highlight(linesOf('{ "a": "b" }'), "json"))!
  expect(part![0]).toEqual([
    { text: '{ "a": ', look: undefined },
    { text: '"b"', look: "text-code-value" },
    { text: " }", look: undefined },
  ])
})
