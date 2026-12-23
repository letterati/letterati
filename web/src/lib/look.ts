import { type Locale, overwriteGetLocale } from "@/paraglide/runtime"

import { pickLocale } from "./pick-locale"
import { preference } from "./preference"

export const themes = ["system", "day", "night"] as const
export type Theme = (typeof themes)[number]

/** With a finger, taking the focus brings up the keyboard over the page. */
export const touch = matchMedia("(hover: none)").matches

const dark = matchMedia("(prefers-color-scheme: dark)")
const root = document.documentElement

function paint(theme: Theme) {
  root.dataset.theme = theme === "system" ? (dark.matches ? "night" : "day") : theme
}

export const theme = preference<Theme>(
  "letterati.theme",
  (kept) => themes.find((t) => t === kept) ?? "system",
  paint,
)
dark.addEventListener("change", () => paint(theme.get()))

/** The fonts, the punctuation and the words the design system brings all
 * follow <html lang>. */
export const locale = preference<Locale>(
  "letterati.locale",
  (kept) => pickLocale(kept, navigator.languages),
  (value) => {
    root.lang = value
  },
)
overwriteGetLocale(() => locale.get())
