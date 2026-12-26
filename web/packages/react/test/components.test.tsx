import { readFileSync } from "node:fs"
import { renderToStaticMarkup as html } from "react-dom/server"
import { describe, expect, it } from "vitest"
import { tokens } from "@letterati/tokens"
import * as L from "../src"
import { colour, MOST, seedOf, stream } from "../src/engrave"

const langs = Object.keys(L.strings)

const one = (standing: "person" | "agent") =>
  html(<L.Letter from={{ name: "A", standing }}>Hello.</L.Letter>)
const say = (p: L.MessageProps) =>
  html(
    <L.Lang value="zh-Hans">
      <L.Message {...p}>
        <p>好。</p>
      </L.Message>
    </L.Lang>,
  )
const lum = (c: number[]) => {
  const [r, g, b] = c.map((x) => (x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4))
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!
}
const ratio = (a: number[], b: number[]) => {
  const [x, y] = [lum(a), lum(b)].toSorted((p, q) => q - p)
  return (x! + 0.05) / (y! + 0.05)
}
const hex = (h: string) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16) / 255)
const button = (o: string) => /<button type="submit"[^>]*>/.exec(o)![0]

describe("words", () => {
  it.each(langs)("%s has every word English has", (l) => {
    expect(Object.keys(L.strings[l]!).toSorted()).toEqual(Object.keys(L.strings.en!).toSorted())
    for (const v of Object.values(L.strings[l]!))
      expect(typeof v === "function" ? v("x" as never) : v).toBeTruthy()
  })
  it.each([
    ["zh-CN", "zh-Hans"],
    ["zh", "zh-Hans"],
    ["zh-Hant-HK", "zh-Hant"],
    ["zh-TW", "zh-Hant"],
    ["ja-JP", "ja"],
    ["ko-KR", "ko"],
    ["fr", "en"],
    ["", "en"],
  ])("%s uses %s", (a, b) => expect(L.wordsFor(a)).toBe(L.strings[b]))
})

describe.each(langs)("in %s", (lang) => {
  const w = L.strings[lang]!,
    from = { name: "Ferney", standing: "agent", place: "Mac mini" } as const
  it("renders every component on the server", () => {
    const out = html(
      <L.Lang value={lang}>
        <L.Letter
          from={from}
          date="9:20"
          notes={["One.", { text: "Two.", href: "#" }]}
          status="writing"
        >
          <p>
            Text
            <L.Letter.Cite n={1} />
          </p>
        </L.Letter>
        <L.Request who="Ferney" ask="Send it?" secondary="Edit" />
        <L.Request who="Ferney" ask="Send it?" settled="Sent." />
        <L.Quote from={from}>Words.</L.Quote>
        <L.Composer to="Ferney" />
        <L.Contents items={[{ title: "The lease", with: "Ferney", state: "awaiting" }]} />
        <L.Switch label="Calendar" defaultChecked />
        <L.Field label="Name" hint="Hint" />
        <L.Field label="About" multiline rows={3} error="Empty." />
        {(["mark", "wordmark", "block", "lockup", "open", "titlepage"] as const).map((k) => (
          <L.Logo key={k} kind={k} />
        ))}
        {(["flower", "factotum", "headpiece"] as const).map((k) => (
          <L.Ornament key={k} kind={k} />
        ))}
        <L.TitlePage title="Letters" framed />
      </L.Lang>,
    )
    expect(out).toContain(`lang="${lang}"`)
    for (const word of [
      w.agent,
      w.awaits,
      w.settled,
      w.allow,
      w.decline,
      w.writing,
      w.to("Ferney"),
      w.send,
      w.letters,
      w.on,
    ])
      expect(out).toContain(word)
    expect(out).not.toMatch(/undefined|NaN|\[object/)
  })
})

it("treats people and agents alike: only the word differs", () => {
  expect(one("person").replace("person", "·")).toBe(one("agent").replace("agent", "·"))
})

describe("Message", () => {
  it("names whoever speaks, with the time beside the name", () =>
    expect(say({ from: { name: "Ferney" }, date: "6:19", via: "Telegram" })).toMatch(
      /Ferney<\/strong><span[^>]*>6:19 · Telegram</,
    ))
  it("leaves the reader unsigned, and says whom the words went to", () => {
    const o = say({ to: ["Codex", "Claude Code"], date: "6:13" })
    expect(o).toContain("致 Codex、Claude Code")
    expect(o).toContain('aria-label="你的消息"')
    expect(o).not.toContain("lt-seal")
  })
  it("says of others too whom their words are for", () =>
    expect(say({ from: { name: "Ferney" }, to: ["Codex", "你"], date: "6:13" })).toMatch(
      /Ferney<\/strong><span[^>]*>致 Codex、你 · 6:13</,
    ))
  it("gives the time once", () => {
    for (const p of [
      { from: { name: "A" }, to: "B" },
      { from: { name: "A" } },
      { from: { name: "A" }, unnamed: true },
      { from: { name: "A" }, follows: true },
      {},
    ])
      expect(say({ ...p, date: "6:19" }).match(/6:19/g)).toHaveLength(1)
  })
  it("says in words that it failed or was whispered", () => {
    expect(say({ state: "failed" })).toContain("未送达")
    expect(say({ whisper: true, to: "Ferney" })).toContain("致 Ferney · 悄悄话")
    expect(say({ whisper: true, from: { name: "A" } })).toContain("悄悄话")
  })
})

describe("light", () => {
  const ref = { current: null },
    party = readFileSync(new URL("../../tokens/src/party.css", import.meta.url), "utf8")
  it("renders on the server, out of the way of a screen reader", () => {
    for (const o of [
      html(<L.Light source={ref} hue={62} name="A" />),
      html(<L.Rule working hue={62} />),
    ]) {
      expect(o).toMatch(/^<canvas[^>]*aria-hidden="true"/)
      expect(o).toContain("--lt-hue:62")
    }
    expect(html(<L.Light source={ref} />)).not.toMatch(/party|--lt-hue/)
  })
  it("runs away from the portrait, never brighter than full", () => {
    const speed = 1.7 / 0.021
    for (let x = 0; x < 900; x += 37) {
      expect(stream(x, 5)).toBeGreaterThanOrEqual(0)
      expect(stream(x, 5)).toBeLessThanOrEqual(1)
      expect(stream(x + speed, 6)).toBeCloseTo(stream(x, 5), 6)
    }
  })
  it("takes the box to run to, and the portrait it comes from, without a trace in the markup", () => {
    expect(html(<L.Light source={ref} into={ref} />)).toBe(html(<L.Light source={ref} />))
    expect(html(<L.Halo from={ref} />)).toBe(html(<L.Halo />))
    expect(html(<L.Light source={ref} asleep clear={[ref, ref]} />)).toBe(
      html(<L.Light source={ref} />),
    )
  })
  it("goes round several with one line, nobody first, and leaves the colours to the canvas", () => {
    const all = [
      { source: ref, hue: 250 },
      { source: ref, hue: 112 },
    ]
    expect(html(<L.Light source={all} />)).toBe(html(<L.Light source={ref} />))
    expect(html(<L.Light source={[]} />)).toBe(html(<L.Light source={ref} />))
    expect(html(<L.Composer to="Ferney、砚秋" from={all} />)).toBe(
      html(<L.Composer to="Ferney、砚秋" />),
    )
    expect(html(<L.Halo from={all} />)).not.toMatch(/party|--lt-hue/)
  })
  it("has as many places in the shader as it is given", () => {
    const src = readFileSync(new URL("../src/engrave.ts", import.meta.url), "utf8")
    for (const part of ["folk[", "inks[", "washes["]) expect(src).toContain(`${part}${MOST}]`)
    expect(src).toContain(`i<${MOST};i++`)
  })
  it("draws every name its own folds, always the same", () => {
    expect(seedOf("Codex")).toBe(seedOf("Codex"))
    expect(new Set(["Ferney", "Codex", "Claude Code", "林", ""].map(seedOf)).size).toBe(5)
  })
  it.each([
    ["day", 0],
    ["night", 1],
  ] as const)("any hue can be read, %s", (th, i) => {
    const [, l, c] = [...party.matchAll(/--lt-party-ink: oklch\((\S+) (\S+) /g)][i]!
    for (let h = 0; h < 360; h++)
      for (const on of ["sheet", "paper"] as const)
        expect(
          ratio(colour([+l!, +c!, h]), hex(tokens.color[on][th])),
          `hue ${h} on ${on}`,
        ).toBeGreaterThanOrEqual(4.5)
  })
  it("fills the portrait that was chosen", () => {
    expect(html(<L.Seal name="F" hue={250} filled />)).toContain(
      'class="lt-seal party lt-seal--filled"',
    )
    expect(html(<L.Seal name="F" />)).toContain('class="lt-seal"')
  })
  it("shows a picture before a mark or a letter", () => {
    const seal = html(<L.Seal name="F" src="/files/1" mark={<svg />} hue={250} />)
    expect(seal).toContain('class="lt-seal party"')
    expect(seal).toMatch(/<img src="\/files\/1" alt=""\/><\/span>$/)
  })
})

it("keeps the name of whom a letter goes to for a screen reader when it is hidden", () => {
  const o = html(
    <L.Lang value="zh-Hans">
      <L.Composer to="Codex" hideTo tools={<i>x</i>} />
    </L.Lang>,
  )
  expect(o).toMatch(/<label class="label lt-composer-to--hidden"[^>]*>致 Codex</)
  expect(o).toContain('<div class="lt-composer-tools"><i>x</i></div>')
  expect(html(<L.Composer to="Codex" />)).not.toMatch(/to--hidden|lt-composer-tools/)
  expect(html(<L.Composer to={["Codex", "Ferney"]} />)).toContain(">To Codex and Ferney</label>")
})

it("tells a screen reader which row of an open list is marked", () => {
  const o = html(<L.Composer to="Codex" list={{ id: "names", active: "names-1" }} />)
  expect(o).toContain('aria-controls="names" aria-activedescendant="names-1"')
  expect(html(<L.Composer to="Codex" />)).not.toMatch(/aria-(controls|activedescendant)/)
})

it("stands the writing box in light, drawn in the colour of whoever it is", () => {
  const o = html(<L.Composer to="Codex" hue={160} working />)
  expect(o).toMatch(
    /<form class="lt-composer lt-lit party"[^>]*><canvas class="lt-halo party" style="--lt-hue:160" aria-hidden="true"><\/canvas><label/,
  )
  expect(html(<L.Halo />)).toBe('<canvas class="lt-halo" aria-hidden="true"></canvas>')
})

it("may be sent with a file alone, and keeps what is answered over the words", () => {
  expect(button(html(<L.Composer to="Codex" />))).toContain("disabled")
  expect(button(html(<L.Composer to="Codex" ready />))).not.toContain("disabled")
  expect(html(<L.Composer to="Codex" above={<i>x</i>} />)).toMatch(
    /<div class="lt-composer-above"><i>x<\/i><\/div><textarea/,
  )
})

it("styles use only variables that tokens define", () => {
  const css = readFileSync(new URL("../src/styles.css", import.meta.url), "utf8"),
    defined = readFileSync(new URL("../../tokens/dist/tokens.css", import.meta.url), "utf8")
  // a name without lt- is a component's own
  for (const [, v] of css.matchAll(/var\(--(lt-[\w-]+)\)/g))
    expect(defined, `--${v}`).toMatch(new RegExp(`--${v}\\s*:`))
  expect(css).not.toMatch(/#[0-9a-f]{3,8}\b/i)
})

it("styles name states by what they mean, never by pigment", () => {
  const css = readFileSync(new URL("../src/styles.css", import.meta.url), "utf8")
  // The logo and a rubricated title are drawings, not states.
  const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)]
    .filter(([, , body]) => /--lt-(on-)?(rubric|sienna|verdigris)\b/.test(body!))
    .map(([, selector]) => selector!.trim())
  expect(rules.toSorted()).toEqual([".lt-logo-dot", ".lt-rubric"])
})
