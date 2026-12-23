import { useEffect, useState } from "react"

import { m } from "@/paraglide/messages"

/** The core's clock may be ahead of this one's. */
const passed = (from: number) => Math.max(0, Math.floor((Date.now() - from) / 1000))

function useSeconds(from: number) {
  const [seconds, setSeconds] = useState(() => passed(from))
  useEffect(() => {
    const timer = setInterval(() => setSeconds(passed(from)), 1000)
    return () => clearInterval(timer)
  }, [from])
  return seconds
}

export function Elapsed({ from }: { from: number }) {
  const seconds = useSeconds(from)
  return (
    <span className="tabular-nums">
      {seconds < 60
        ? m.chat_seconds({ seconds })
        : m.chat_minutes({ minutes: Math.floor(seconds / 60), seconds: seconds % 60 })}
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
