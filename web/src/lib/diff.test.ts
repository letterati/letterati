import { expect, test } from "vitest"

import { byDirectory, linesOf, permissions, rowsOf } from "./diff"

test("each line of a diff has the number it has in its file", () => {
  const rows = rowsOf(
    "@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n@@ -20 +20,2 @@ func main() {\n--- x\n+++ y\n+z\n\\ No newline at end of file\n",
  )
  expect(rows.map((r) => [r.sign, r.at, r.text])).toEqual([
    [" ", 1, "a"],
    ["-", 2, "b"],
    ["+", 2, "B"],
    [" ", 3, "c"],
    ["@", 0, "func main() {"],
    ["-", 20, "-- x"],
    ["+", 20, "++ y"],
    ["+", 21, "z"],
    ["\\", 0, "No newline at end of file"],
  ])
  expect(rowsOf("@@ -0,0 +1 @@\n+new\n")).toEqual([{ sign: "+", at: 1, text: "new" }])
  expect(rowsOf("@@ -7,2 +7,2 @@\n x\n")[0]).toEqual({ sign: "@", at: 0, text: "" })
  expect(rowsOf("")).toEqual([])
})

test("a file ends with its last line", () => {
  expect(linesOf("a\r\n\nb\n").map((r) => [r.at, r.text])).toEqual([
    [1, "a"],
    [2, ""],
    [3, "b"],
  ])
  expect(linesOf("")).toEqual([])
  expect(linesOf("x".repeat(9000))[0]!.text).toHaveLength(4001)
})

test("files stand together by their directory", () => {
  const files = ["a", "web/src/b", "web/src/c", "web/d"].map((path) => ({ path }))
  expect(byDirectory(files).map((g) => [g.directory, g.files.length])).toEqual([
    ["", 1],
    ["web/src/", 2],
    ["web/", 1],
  ])
})

test("a mode is written as one sets it", () => {
  expect(permissions(0o100644)).toBe("644")
  expect(permissions(0o100755)).toBe("755")
})
