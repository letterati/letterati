import { renderToStaticMarkup as html } from "react-dom/server"
import { expect, test } from "vitest"

import { Article } from "./markdown"

const of = (text: string) => html(<Article>{text}</Article>)

test("an article has headings, lists, code and tables", () => {
  const all = of(
    "# One\n\nSome **bold** and `code`.\n\n- a\n- b\n\n```go\nx := 1 < 2\n```\n\n| a | b |\n|---|--:|\n| 1 | 2 |",
  )
  for (const part of ["<h3", "<strong>bold", "<code", "<ul", "<table", "x := 1 &lt; 2"])
    expect(all).toContain(part)
  // No heading takes the place of the page's own.
  expect(all).not.toMatch(/<h[12]/)
})

test("HTML in it is text", () => {
  const all = of(
    '<script>x()</script>\n\n<img src=x onerror="x()"> <b style="position:fixed">b</b>',
  )
  expect(all).not.toMatch(/<(script|img|b)\b/)
  expect(all).toContain("&lt;script&gt;")
})

test("a link leads to the web or nowhere", () => {
  expect(of("[a](https://example.org)")).toContain('href="https://example.org"')
  for (const to of [
    "javascript:x()",
    "JaVaScRiPt:x()",
    "data:text/html,x",
    "/settings",
    "//e.org",
    "a.go:3",
  ])
    expect(of(`[a](${to})`)).not.toContain("href")
  expect(of("[a][1]\n\n[1]: javascript:x()")).not.toContain("href")
  expect(of("<javascript:x()>")).not.toContain("href")
})

test("no picture is loaded", () => {
  const all = of("![A cat](https://example.org/cat.png) ![x](data:image/png;base64,AA)")
  expect(all).not.toContain("<img")
  expect(all).toContain('href="https://example.org/cat.png"')
  expect(all).toContain("A cat")
})

test("what cannot be seen is not there", () => {
  expect(of("a\u202eb\u0000c\u001b[31md")).toContain("abcd")
})
