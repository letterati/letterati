import { createHash } from "node:crypto"
import fs from "node:fs"
import { createRequire } from "node:module"

import type { Plugin } from "vite"

const { resolve } = createRequire(import.meta.url)

const read = (name: string) => fs.readFileSync(resolve(`emojibase-data/${name}`), "utf8")

/** The languages of the pages, by what emojibase-data calls them. */
const languages = ["en", "zh"]

interface Emoji {
  emoji: string
  label: string
  tags?: string[]
  version: number
  group?: number
  subgroup?: number
}

/** What emoji are called, for choosing one: the files that Frimousse asks for, from
 * Letterati itself and not from the CDN it would ask, which the policy of the pages forbids
 * and which would learn of it. They lie under assets/, which browsers keep for good, at an
 * address that changes with what is in them. A page asks for its own language alone. */
export function emojiData(): Plugin {
  const all = languages.flatMap((language) => {
    const messages = read(`${language}/messages.json`)
    const { groups } = JSON.parse(messages) as { groups: { key: string; order: number }[] }
    // A skin tone or hair alone is no emoji, though a search would find it.
    const parts = groups.find((g) => g.key === "component")?.order
    const emoji = JSON.parse(read(`${language}/data.json`)) as Emoji[]
    // Nothing compresses what the core serves, and most of it is skin tones, of which none
    // can be chosen.
    const data = emoji
      .filter((e) => e.group !== undefined && e.group !== parts)
      .map((e) => ({
        emoji: e.emoji,
        label: e.label,
        tags: e.tags,
        version: e.version,
        group: e.group,
        subgroup: e.subgroup,
      }))
    return [
      [`${language}/data.json`, JSON.stringify(data)],
      [`${language}/messages.json`, messages],
    ] as const
  })
  const hash = createHash("sha256").update(JSON.stringify(all)).digest("hex").slice(0, 8)
  const directory = `assets/emoji-${hash}`
  const files = new Map<string, string>([...all, ["LICENSE.txt", read("LICENSE")]])
  return {
    name: "letterati:emoji",
    config: () => ({ define: { "import.meta.env.EMOJI_DATA": JSON.stringify(`/${directory}`) } }),
    configureServer({ middlewares }) {
      middlewares.use((req, res, next) => {
        const file = req.url?.startsWith(`/${directory}/`)
          ? files.get(req.url.slice(directory.length + 2))
          : undefined
        if (file === undefined) return next()
        res.setHeader("Content-Type", "application/json")
        return res.end(file)
      })
    },
    generateBundle() {
      for (const [name, source] of files)
        this.emitFile({ type: "asset", fileName: `${directory}/${name}`, source })
    },
  }
}
