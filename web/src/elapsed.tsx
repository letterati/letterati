import { type ReactNode, useEffect, useState } from "react"

import { m } from "@/paraglide/messages"

/** The core's clock may be ahead of this one's. */
const passed = (from: number) => Math.max(0, Math.floor((Date.now() - from) / 1000))
const left = (to: number) => Math.ceil((to - Date.now()) / 1000)

function useSeconds(at: number, count = passed) {
  const [seconds, setSeconds] = useState(() => count(at))
  useEffect(() => {
    const timer = setInterval(() => setSeconds(count(at)), 1000)
    return () => clearInterval(timer)
  }, [at, count])
  return seconds
}

export const span = (seconds: number) =>
  seconds < 60
    ? m.chat_seconds({ seconds })
    : m.chat_minutes({ minutes: Math.floor(seconds / 60), seconds: seconds % 60 })

export function Elapsed({ from }: { from: number }) {
  return <span className="tabular-nums">{span(useSeconds(from))}</span>
}

/** What there is to say until something begins, if that is still a while away,
 * and how long it is. */
export function Until({ at, children }: { at: number; children: ReactNode }) {
  const seconds = useSeconds(at, left)
  if (seconds <= 5) return null
  return (
    <span className="flex justify-between gap-2.5">
      <span className="truncate">{children}</span>
      {/* Nobody wants every second of it read out. */}
      <span aria-hidden className="shrink-0 tabular-nums">
        {span(seconds)}
      </span>
    </span>
  )
}

/** For how long already, once it takes longer than one would wait without a
 * word. */
export function Slow({ from }: { from: number }) {
  const seconds = useSeconds(from)
  if (seconds < 15) return null
  return (
    <span className="tabular-nums">
      {seconds < 60
        ? m.first_slow_seconds({ seconds })
        : m.first_slow_minutes({ minutes: Math.floor(seconds / 60), seconds: seconds % 60 })}
    </span>
  )
}
