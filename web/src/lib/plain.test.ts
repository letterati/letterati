import { expect, test } from "vitest"

import { firstLine, plain, pretty } from "./plain"

test("nothing is left of what cannot be seen", () => {
  expect(plain("\u001b[1;31mFAIL\u001b[0m\tx\r\nnext\u0000\u0007")).toBe("FAIL\tx\nnext")
  expect(plain("\u001b]0;title\u0007go\u001b]8;;https://e.org\u001b\\ on")).toBe("go on")
  expect(plain("rm \u202egnp.x\u2066")).toBe("rm gnp.x")
  expect(plain("中文 👩‍👩‍👧 é")).toBe("中文 👩‍👩‍👧 é")
})

test("a line stands for a text", () => {
  expect(firstLine("\n\n  go test ./...\n| tail")).toBe("go test ./...")
  expect(firstLine("")).toBe("")
})

test("JSON is set in lines, and what is none stays", () => {
  expect(pretty('{"a":[1]}')).toBe('{\n  "a": [\n    1\n  ]\n}')
  expect(pretty("{")).toBe("{")
})
