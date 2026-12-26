import { type Theme, tokens } from "@letterati/tokens"

/** The shape is Shiki's ThemeRegistration, written out so that Shiki is not a dependency. */
export interface LetteratiTheme {
  name: string
  displayName: string
  type: "light" | "dark"
  colors: Record<string, string>
  tokenColors: {
    scope?: string[]
    settings: { foreground?: string; background?: string; fontStyle?: string }
  }[]
}

const rule = (scope: string[], foreground: string, fontStyle?: string) => ({
  scope,
  settings: { foreground, ...(fontStyle !== undefined && { fontStyle }) },
})

/** Ink and two blues. Red would read as something waiting for a person. */
const theme = (name: string, th: Theme): LetteratiTheme => {
  const c = (n: keyof typeof tokens.color) => tokens.color[n][th],
    ink = c("ink"),
    soft = c("ink-soft"),
    keyword = c("code-keyword"),
    value = c("code-value")
  return {
    name,
    displayName: `Letterati ${th}`,
    type: th === "day" ? "light" : "dark",
    colors: {
      "editor.background": c("paper"),
      "editor.foreground": ink,
      "editorLineNumber.foreground": soft,
      "editor.selectionBackground": c("sugar"),
    },
    tokenColors: [
      { settings: { foreground: ink, background: c("paper") } },
      rule(["comment", "punctuation.definition.comment", "string.comment", "markup.quote"], soft),
      rule(
        [
          "keyword",
          "storage",
          "storage.type",
          "storage.modifier",
          "keyword.operator.new",
          "keyword.operator.expression",
          "keyword.control",
          "entity.name.tag",
          "markup.heading",
          "markup.bold",
        ],
        keyword,
        "bold",
      ),
      rule(
        ["keyword.operator", "punctuation", "meta.brace", "storage.type.function.arrow"],
        ink,
        "",
      ),
      rule(
        [
          "string",
          "string.quoted",
          "string.template",
          "punctuation.definition.string",
          "constant",
          "constant.numeric",
          "constant.language",
          "variable.other.constant",
          "support.constant",
          "support.type.property-name",
          "entity.other.attribute-name",
          "markup.inline.raw",
          "markup.underline.link",
          "string.regexp",
        ],
        value,
      ),
      rule(
        [
          "entity.name",
          "entity.name.function",
          "support.function",
          "variable",
          "variable.parameter",
          "support.class",
          "support.type",
        ],
        ink,
      ),
      rule(["markup.italic"], ink, "italic"),
      rule(["string.unquoted"], ink),
      // Its keys are names, and what they hold are the values.
      rule(["support.type.property-name.json"], ink),
      rule(
        ["markup.inserted", "punctuation.definition.inserted", "meta.diff.header.to-file"],
        c("added"),
      ),
      rule(
        ["markup.deleted", "punctuation.definition.deleted", "meta.diff.header.from-file"],
        c("removed"),
      ),
    ],
  }
}

export const letteratiDay = theme("letterati-day", "day")
export const letteratiNight = theme("letterati-night", "night")
