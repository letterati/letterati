import type { Locale } from "@/paraglide/runtime"

/** Where the pages leave their language for the service worker, which finds no other storage of
 * theirs that it can read. */
export const languageKept = "letterati.language"

/** Has the browser keep the service worker, sw.ts, and tells it the language of the pages. Not
 * every browser has them, and none has them over plain HTTP. */
export async function registerWorker(language: Locale) {
  await (await caches.open(languageKept)).put("/", new Response(language))
  return navigator.serviceWorker.register("/sw.js")
}
