import { useSyncExternalStore } from "react"

import { type Locale, overwriteGetLocale } from "@/paraglide/runtime"

import { pickLocale } from "./pick-locale"
import { preference } from "./preference"

export const themes = ["system", "day", "night"] as const
export type Theme = (typeof themes)[number]

/** With a finger, taking the focus brings up the keyboard over the page. */
export const touch = matchMedia("(hover: none)").matches

/** As narrow as a phone, where the list of agents and one of them do not fit
 * beside each other. The same as Tailwind's max-md. */
const phone = matchMedia("(width < 48rem)")
const watchPhone = (changed: () => void) => {
  phone.addEventListener("change", changed)
  return () => phone.removeEventListener("change", changed)
}
export const usePhone = () => useSyncExternalStore(watchPhone, () => phone.matches)

const dark = matchMedia("(prefers-color-scheme: dark)")
const root = document.documentElement

function paint(theme: Theme) {
  root.dataset.theme = theme === "system" ? (dark.matches ? "night" : "day") : theme
  // What the browser or the phone draws around the page goes with it.
  const paper = getComputedStyle(root).getPropertyValue("--lt-paper")
  for (const meta of document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]'))
    if (paper) meta.content = paper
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
