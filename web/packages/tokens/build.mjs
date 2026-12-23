// tokens.json → dist/tokens.css (variables, text classes, language rules) and dist/index.js + .d.ts
import { mkdirSync, readFileSync, writeFileSync } from "node:fs"

const here = new URL("./", import.meta.url)
const T = JSON.parse(readFileSync(new URL("tokens.json", here), "utf8"))
const themes = T.color.themes.map((t) => t.id)
const perTheme = [...T.color.tokens, ...T.shadow.tokens]
const plain = ["spacing", "radius", "measure"].flatMap((k) => T[k].tokens)
const byName = new Map(perTheme.map((t) => [t.name, t]))

for (const t of perTheme)
  for (const th of themes) if (!(th in t.value)) throw new Error(`${t.name} has no value for ${th}`)

const P = "--lt-" // every variable carries it, so none meets another library's
const css = (v) =>
  v.replace(/^\{(.+)\}$/, (_, n) => {
    if (!byName.has(n)) throw new Error(`alias of a missing token: ${n}`)
    return `var(${P}${n})`
  })
const resolve = (v, th) => {
  const m = /^\{(.+)\}$/.exec(v)
  return m ? resolve(byName.get(m[1]).value[th], th) : v
}
const vars = (th, pad) =>
  perTheme.map((t) => `${pad}${P}${t.name}: ${css(t.value[th])};`).join("\n")
const scheme = { day: "light", night: "dark" }

let out = `/* @letterati/tokens. Generated from tokens.json by build.mjs. */\n:root, [data-theme="day"] {\n  color-scheme: light;\n${vars("day", "  ")}\n}\n`
out += `[data-theme="night"] {\n  color-scheme: dark;\n${vars("night", "  ")}\n}\n`
out += `/* With no data-theme on <html>, follow the system. */\n@media (prefers-color-scheme: dark) {\n  :root:not([data-theme]) {\n    color-scheme: dark;\n${vars("night", "    ")}\n  }\n}\n`
out += `:root {\n${plain.map((t) => `  ${P}${t.name}: ${t.value};`).join("\n")}\n${Object.entries(
  T.type.families,
)
  .map(([k, v]) => `  ${P}font-${k}: ${v};`)
  .join("\n")}\n}\n\n`
out += `/* The page itself. No specificity, so anything overrides it. */\n:where(html) { background: var(${P}paper); color: var(${P}ink); }\n\n`
const styles = T.type.groups.flatMap((g) =>
  g.styles.map((s) => ({ ...s, family: s.family ?? g.family })),
)
out +=
  styles
    .map(
      (s) =>
        `.${s.name} { font-family: var(${P}font-${s.family}); font-size: ${s.fontSize}; line-height: ${s.lineHeight}; font-weight: ${s.fontWeight};${s.letterSpacing ? ` letter-spacing: ${s.letterSpacing};` : ""}${s.fontStyle ? ` font-style: ${s.fontStyle};` : ""} }`,
    )
    .join("\n") + "\n\n"
out += `${readFileSync(new URL("src/lang.css", here), "utf8")}\n${readFileSync(new URL("src/work.css", here), "utf8")}\n${readFileSync(new URL("src/party.css", here), "utf8")}`

const js = {
  color: Object.fromEntries(
    T.color.tokens.map((t) => [
      t.name,
      Object.fromEntries(themes.map((th) => [th, resolve(t.value[th], th)])),
    ]),
  ),
  shadow: Object.fromEntries(T.shadow.tokens.map((t) => [t.name, t.value])),
  spacing: Object.fromEntries(T.spacing.tokens.map((t) => [t.name, t.value])),
  radius: Object.fromEntries(T.radius.tokens.map((t) => [t.name, t.value])),
  measure: Object.fromEntries(T.measure.tokens.map((t) => [t.name, t.value])),
  font: T.type.families,
  type: Object.fromEntries(
    styles.map(({ name, family, fontSize, lineHeight, fontWeight, letterSpacing, fontStyle }) => [
      name,
      {
        family,
        fontSize,
        lineHeight,
        fontWeight,
        ...(letterSpacing && { letterSpacing }),
        ...(fontStyle && { fontStyle }),
      },
    ]),
  ),
}
const names = [...perTheme, ...plain]
  .map((t) => t.name)
  .concat(Object.keys(T.type.families).map((k) => `font-${k}`))
const literal = (v) => JSON.stringify(v, null, 2)
const dts = (v) =>
  typeof v === "object"
    ? `{\n${Object.entries(v)
        .map(([k, x]) => `readonly ${JSON.stringify(k)}: ${dts(x)};`)
        .join("\n")}\n}`
    : JSON.stringify(v)
const doc = Object.fromEntries(perTheme.concat(plain).map((t) => [t.name, t.usage]))

mkdirSync(new URL("dist/", here), { recursive: true })
writeFileSync(new URL("dist/tokens.css", here), out)
writeFileSync(
  new URL("dist/index.js", here),
  `// Generated from tokens.json by build.mjs.\nexport const themes = ${literal(themes)};\nexport const tokens = ${literal(js)};\nconst names = new Set(${literal(names)});\n/** cssVar('ink') is 'var(--lt-ink)'. */\nexport function cssVar(name) { if (!names.has(name)) throw new Error(\`No such token: \${name}\`); return \`var(${P}\${name})\`; }\n`,
)
writeFileSync(
  new URL("dist/index.d.ts", here),
  `// Generated from tokens.json by build.mjs.\nexport declare const themes: readonly [${themes.map((t) => JSON.stringify(t)).join(", ")}];\nexport type Theme = (typeof themes)[number];\nexport declare const tokens: ${dts(js)};\nexport interface TokenUsage {\n${names.map((n) => `  ${doc[n] ? `/** ${doc[n].replace(/\*\//g, "")} */\n  ` : ""}${JSON.stringify(n)}: string;`).join("\n")}\n}\nexport type TokenName = keyof TokenUsage;\n/** \`cssVar('ink')\` is \`'var(--lt-ink)'\`. */\nexport declare function cssVar<N extends TokenName>(name: N): \`var(${P}\${N})\`;\n`,
)
console.log(`tokens: ${names.length} variables, ${styles.length} text styles`)
