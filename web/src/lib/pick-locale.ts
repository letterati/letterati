import type { Locale } from "@/paraglide/runtime"

/** The language to show: the one chosen here before, else the first of the
 * browser's that there is a translation for. Browsers say zh-CN or zh-Hans-CN
 * where the translation is called zh-Hans. */
export function pickLocale(kept: string | null, browser: readonly string[]): Locale {
  if (kept === "en" || kept === "zh-Hans") return kept
  for (const tag of browser) {
    const { language } = new Intl.Locale(tag)
    if (language === "zh") return "zh-Hans"
    if (language === "en") return "en"
  }
  return "en"
}
