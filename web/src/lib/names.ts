import type { Locale } from "@/paraglide/runtime"

/** Several names within a sentence. English is that of Britain, which writes
 * no comma before the last one, as the pages do not either. */
export const joined = (names: string[], language: Locale) =>
  new Intl.ListFormat(language === "en" ? "en-GB" : language).format(names)
