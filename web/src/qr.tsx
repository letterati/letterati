import { useMemo } from "react"
import { encode } from "uqr"

/** How much empty ground a scanner needs around a code, in squares. */
const quiet = 4
/** How wide a square is. With a part of a pixel some would be wider than others,
 * and a scanner does not read them. */
const pixels = 4

/** An address for a phone to scan. It is dark on light at night as well: not
 * every scanner reads the other way round. */
export function QR({ children: address, label }: { children: string; label: string }) {
  const { size, dark } = useMemo(() => {
    const { data, size: across } = encode(address, { border: quiet })
    return {
      size: across,
      dark: data.flatMap((row, y) => row.map((on, x) => (on ? `M${x} ${y}h1v1h-1z` : ""))).join(""),
    }
  }, [address])
  return (
    <svg
      data-theme="day"
      role="img"
      aria-label={label}
      width={size * pixels}
      viewBox={`0 0 ${size} ${size}`}
      shapeRendering="crispEdges"
      className="h-auto max-w-full bg-card text-foreground"
    >
      <path d={dark} fill="currentColor" />
    </svg>
  )
}
