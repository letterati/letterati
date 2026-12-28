const { userAgent, maxTouchPoints } = navigator

/** An iPad calls itself a Mac, which has no screen to touch. */
const isIPad = /iPad/.test(userAgent) || (/Macintosh/.test(userAgent) && maxTouchPoints > 1)

/** Every browser there is Safari underneath. */
export const isIOS = isIPad || /iPhone/.test(userAgent)

/** Whether Letterati was opened from the home screen, or installed. */
export const isInstalled =
  matchMedia("(display-mode: standalone)").matches ||
  ("standalone" in navigator && navigator.standalone === true)

const first = (names: [string, boolean | RegExp][]) =>
  names.find(([, is]) => (typeof is === "boolean" ? is : is.test(userAgent)))?.[0]

/** What to call this browser where nobody has given it a name. */
export function browser() {
  const system = first([
    ["iPadOS", isIPad],
    ["iOS", isIOS],
    ["Android", /Android/],
    ["macOS", /Macintosh/],
    ["Windows", /Windows/],
    ["Linux", /Linux/],
  ])
  const program = first([
    ["Edge", /Edg/],
    ["Firefox", /Firefox|FxiOS/],
    ["Chrome", /Chrome|CriOS/],
    ["Safari", /Safari/],
  ])
  return [system, program].filter(Boolean).join(" · ")
}
