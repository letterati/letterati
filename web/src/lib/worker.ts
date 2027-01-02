import type { Locale } from "@/paraglide/runtime"

/** Has the browser keep the service worker, sw.ts, in the language of the pages. It is the same
 * one each time. Not every browser has them, and none has them over plain HTTP. */
export const registerWorker = (language: Locale) =>
  navigator.serviceWorker.register(`/sw.js?lang=${language}`)
