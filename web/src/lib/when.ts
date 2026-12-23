import { locale } from "./look"

/** The time alone today, and with its day before that. */
export function when(at: number) {
  const then = new Date(at)
  const now = new Date()
  const time = { hour: "numeric", minute: "2-digit" } as const
  if (then.toDateString() === now.toDateString()) return then.toLocaleTimeString(locale.get(), time)
  const day = { month: "long", day: "numeric", ...time } as const
  return then.toLocaleString(
    locale.get(),
    then.getFullYear() === now.getFullYear() ? day : { year: "numeric", ...day },
  )
}
