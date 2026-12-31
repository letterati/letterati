import { renderToStaticMarkup as html } from "react-dom/server"
import { expect, test, vi } from "vitest"

import { Sticker_Format as Format } from "@rpc/letterati/v1/conversations_pb"

const mine = "b5c7db7d-10fe-4db8-a110-1ad9d1a60fe6"
vi.mock("@/lib/rooms", () => ({
  useFound: (ids: string[]) => new Map(ids.filter((id) => id === mine).map((id) => [id, { id }])),
}))
vi.mock("@/room-link", () => ({ RoomCard: () => <hr />, RoomName: () => <u /> }))
vi.mock("@tanstack/react-router", () => ({ Link: () => <s /> }))
const { Article } = await import("./markdown")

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

test("a single line break is kept, for the page to show", () => {
  expect(of("one\ntwo\n\nthree")).toMatch(/pre-line.*<p>one\ntwo<\/p><p>three<\/p>/s)
  expect(of("- one\n  two\n- three")).toMatch(/>one\ntwo<\/li>/)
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

test("bold and emphasis need no spaces around them in Chinese", () => {
  const cases = {
    "**中文。**后面": "<strong>中文。</strong>后面",
    "前面**「引用」**后面": "前面<strong>「引用」</strong>后面",
    "前面**“引用”**": "前面<strong>“引用”</strong>",
    "前面**（括号）**，后面": "前面<strong>（括号）</strong>，后面",
    "《书》**《书》**书": "《书》<strong>《书》</strong>书",
    "**注意:**后面": "<strong>注意:</strong>后面",
    "*强调。*后面": "<em>强调。</em>后面",
    "前面*「强调」*后面": "前面<em>「强调」</em>后面",
    "***都有。***后面": "<em><strong>都有。</strong></em>后面",
    "**甲。**乙**丙。**丁": "<strong>甲。</strong>乙<strong>丙。</strong>丁",
    "（**重点**）和**重点**": "（<strong>重点</strong>）和<strong>重点</strong>",
    "**Plain** and *plain*.": "<strong>Plain</strong> and <em>plain</em>.",
  }
  for (const [text, page] of Object.entries(cases)) expect(of(text)).toContain(`<p>${page}</p>`)
  expect(of("- **第一：**做这个")).toContain("<strong>第一：</strong>做这个")
  expect(of("用**`x`**做")).toMatch(/用<strong><code[^>]*>x<\/code><\/strong>做/)
})

test("asterisks that are none of these stay as they are", () => {
  for (const text of ["2 * 3 * 4", "\\*\\*中文。\\*\\*后面", "**中文。"])
    expect(of(text)).toContain(`<p>${text.replaceAll("\\", "")}</p>`)
  expect(of("a `**中文。**后面` b")).toContain(">**中文。**后面</code>")
  expect(of("```\n前**「中文。」**后\n```")).toContain(">前**「中文。」**后</code>")
  expect(of("**用 `a。**b`。**后面")).toMatch(
    /<strong>用 <code[^>]*>a。\*\*b<\/code>。<\/strong>后面/,
  )
  expect(of("[a](https://example.org/。**b)")).not.toContain("\u2060")
  expect(of("**中文。**后面 `。**后`")).not.toContain("\u2060")
})

test("a custom emoji is a picture wherever words are, and as written where they are none", () => {
  const cat = { format: Format.STATIC, emoji: "😽", emojiId: "7", name: "*cat* | `_`" }
  const emoji = [{ id: "f", small: false, sticker: cat }]
  const by = (text: string) => html(<Article emoji={emoji}>{text}</Article>)
  const seen = /<img src="\/files\/f" alt="😽"[^>]*>/
  const tags = ['<emoji id="7">😽</emoji>', `<emoji>${cat.name}</emoji>`]
  for (const tag of tags) {
    for (const text of [
      tag,
      `a ${tag} b`,
      `**好。${tag}**后面`,
      `- one\n- ${tag}`,
      `[a ${tag}](https://example.org)`,
      `# ${tag}`,
      `| a |\n|---|\n| ${tag} |`,
    ]) {
      expect(by(text), text).toMatch(seen)
      expect(by(text), text).not.toMatch(/&lt;|[\u{f0000}-\u{ffffd}]/u)
    }
    expect(by(`**好。${tag}**后面`)).toMatch(/<strong>好。<img[^>]*><\/strong>后面/)
    const written = tag.replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;")
    expect(by(`${tag}\n\n\`\`\`\n${tag}\n\`\`\``)).toContain(`>${written}</code>`)
  }
  expect(by(`\`${tags[0]}\``)).toContain(">&lt;emoji id=&quot;7&quot;&gt;😽&lt;/emoji&gt;</code>")
  // Without its picture it is what it stands for.
  const without = by('a <emoji id="8">🎈</emoji> <emoji>dog</emoji>')
  expect(without).toMatch(/<p>a <span[^>]*>🎈<\/span> dog<\/p>/)
  expect(of(tags[0]!)).toContain("&lt;emoji")
})

test("a custom emoji brings no HTML with it", () => {
  const sticker = { format: Format.STATIC, emoji: '"><b>x', emojiId: "7", name: "" }
  const emoji = [{ id: "f", small: false, sticker }]
  const all = html(
    <Article emoji={emoji}>
      {
        '<emoji id="7">" onerror="x()</emoji> <emoji id="8"><img src=x></emoji> <emoji>&lt;b&gt;</emoji> <emoji onclick="x()">y</emoji>'
      }
    </Article>,
  )
  expect(all).not.toMatch(/<(?:emoji|b)\b| onerror="| onclick="/)
  expect(all.match(/<img/g)).toHaveLength(1)
})

const inside = (text: string) =>
  html(<Article cards>{text}</Article>).replace(/^<div[^>]*>|<\/div>$/g, "")

test("a room is shown by itself only where no sentence would lack it", () => {
  const link = `[Garden](https://old.example.org/rooms/${mine})`
  for (const [text, page] of [
    [link, "<hr/>"],
    [`https://old.example.org/rooms/${mine}`, "<hr/>"],
    [`Done. ${link}`, "<p>Done. </p><hr/>"],
    [`做完了：${link}。`, "<p>做完了：</p><hr/>"],
    [`One\n${link}\ntwo`, "<p>One</p><hr/><p>two</p>"],
    [`${link}\n${link}`, "<hr/><hr/>"],
    [`见${link}`, "<p>见<u></u></p>"],
    [`Done. ${link}\n\nMore.`, "<p>Done. <u></u></p><p>More.</p>"],
    [`在${link}交付。`, "<p>在<u></u>交付。</p>"],
  ])
    expect(inside(text!), text).toBe(page)
  expect(of(link)).toContain("<p><u></u></p>")
})

test("a room of another Letterati stays the link it is", () => {
  const to = "https://example.org/rooms/00000000-10fe-4db8-a110-1ad9d1a60fe6"
  const all = html(<Article cards>{`Done.\n[Theirs](${to})`}</Article>)
  expect(all).toMatch(/<p>Done\.\n<a href="[^"]*"[^>]*>Theirs<\/a><\/p>/)
  expect(all).toContain(`href="${to}"`)
  // Only an address that is that of a room, and of nothing below or beside it.
  expect(of(`[a](https://example.org/x/rooms/${mine})`)).toContain("<a ")
})
