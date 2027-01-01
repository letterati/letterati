import { locale } from "./look"

const time = { hour: "numeric", minute: "2-digit" } as const

/** The time alone, where the day is plain. */
export const timeOf = (at: number) => new Date(at).toLocaleTimeString(locale.get(), time)

/** The time alone today, and with its day before that. */
export function when(at: number, month: "long" | "short" = "long") {
  const then = new Date(at)
  const now = new Date()
  if (then.toDateString() === now.toDateString()) return timeOf(at)
  const day = { month, day: "numeric", ...time } as const
  return then.toLocaleString(
    locale.get(),
    then.getFullYear() === now.getFullYear() ? day : { year: "numeric", ...day },
  )
}

/** Whether two moments are on one day, where the user is. */
export const sameDay = (a: number, b: number) =>
  new Date(a).toDateString() === new Date(b).toDateString()

/** The day alone. */
export const dayOf = (at: number) =>
  new Date(at).toLocaleDateString(locale.get(), {
    ...(new Date(at).getFullYear() !== new Date().getFullYear() && { year: "numeric" }),
    month: "long",
    day: "numeric",
  })

/** The day as one speaks of it, for what stands under it: its weekday, and that it is today
 * or next to it. */
export function dayNamed(at: number, now = Date.now()) {
  const then = new Date(at)
  const day = then.toLocaleDateString(locale.get(), {
    ...(then.getFullYear() !== new Date(now).getFullYear() && { year: "numeric" }),
    month: "long",
    day: "numeric",
    weekday: "long",
  })
  // By midday, since a day may have an hour more or less.
  const away = Math.round((new Date(at).setHours(12) - new Date(now).setHours(12)) / 86_400_000)
  if (Math.abs(away) > 1) return day
  const near = new Intl.RelativeTimeFormat(locale.get(), { numeric: "auto" }).format(away, "day")
  return `${near.charAt(0).toLocaleUpperCase(locale.get())}${near.slice(1)} · ${day}`
}

/** The clock in a zone, with its day where that may be another one than here.
 * Nothing when this browser does not know the zone, as the core may. */
export function clockIn(at: number, timeZone: string, alone = false) {
  const day = alone ? {} : ({ month: "long", day: "numeric" } as const)
  try {
    return new Date(at).toLocaleString(locale.get(), {
      ...day,
      hour: "numeric",
      minute: "2-digit",
      timeZone,
    })
  } catch {
    return undefined
  }
}

/** How long something takes, in the largest units that say it exactly. */
export function span(seconds: number) {
  const parts = [
    ["day", Math.floor(seconds / 86_400)],
    ["hour", Math.floor(seconds / 3_600) % 24],
    ["minute", Math.floor(seconds / 60) % 60],
    ["second", seconds % 60],
  ] as const
  return parts
    .filter(([, count]) => count > 0)
    .map(([unit, count]) =>
      count.toLocaleString(locale.get(), { style: "unit", unit, unitDisplay: "long" }),
    )
    .join(" ")
}
