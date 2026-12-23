import type { CSSProperties } from "react"
import { cx } from "./cx"
import { Pair, Sort } from "./Logo"

export interface OrnamentProps {
  kind?: "flower" | "factotum" | "headpiece"
  /** set into the factotum; without one it holds the mark */
  letter?: string
  size?: number | string
  className?: string
  style?: CSSProperties
}
/** Printer's flowers, all built from the one comma. */
export function Ornament({ kind = "flower", letter, size, className, style }: OrnamentProps) {
  const cls = cx("lt-ornament", className)
  if (kind === "headpiece")
    return (
      <svg
        className={cls}
        style={{ width: size || "100%", ...style }}
        viewBox="0 0 1600 144"
        aria-hidden="true"
      >
        <g fill="currentColor">
          <rect width="1600" height="6" />
          <rect y="14" width="1600" height="2" />
          <rect y="128" width="1600" height="2" />
          <rect y="138" width="1600" height="6" />
        </g>
        {Array.from({ length: 28 }, (_, i) => (
          <Sort
            key={i}
            cut="sortSmall"
            x={(1600 / 28) * (i + 0.5)}
            y={i % 2 ? 78 : 66}
            s={0.17}
            r={i % 2 ? 0 : 180}
          />
        ))}
      </svg>
    )
  if (kind === "factotum") {
    const c = 125,
      border = Array.from({ length: 7 }, (_, i) => {
        const t = c * (i + 0.5),
          e = 1000 - c / 2
        const four = [
          [t, c / 2],
          [e, t],
          [1000 - t, e],
          [c / 2, 1000 - t],
        ] as const
        return four.map(([x, y], k) => (
          // oxlint-disable-next-line react/no-array-index-key -- always the same ones
          <Pair key={`${i}-${k}`} cut="small" x={x} y={y} h={95} r={k * 90} />
        ))
      })
    return (
      <svg
        className={cls}
        style={{ width: size || 120, ...style }}
        viewBox="0 0 1000 1000"
        role={letter ? "img" : undefined}
        aria-label={letter}
        aria-hidden={letter ? undefined : true}
      >
        {border}
        <rect
          x="142"
          y="142"
          width="716"
          height="716"
          fill="none"
          stroke="currentColor"
          strokeWidth="5"
        />
        {letter ? (
          <text
            className="lt-factotum-letter"
            x="500"
            y="722"
            textAnchor="middle"
            fontSize="640"
            fill="currentColor"
          >
            {letter}
          </text>
        ) : (
          <Pair x={500} y={500} h={530} />
        )}
      </svg>
    )
  }
  return (
    <svg
      className={cls}
      style={{ width: size || 48, ...style }}
      viewBox="0 0 1000 1000"
      aria-hidden="true"
    >
      {[0, 1, 2, 3, 4, 5].map((i) => {
        const a = ((i * 60 - 90) * Math.PI) / 180
        return (
          <Sort
            key={i}
            x={+(500 + 300 * Math.cos(a)).toFixed(2)}
            y={+(500 + 300 * Math.sin(a)).toFixed(2)}
            s={1.04}
            r={i * 60 - 30}
          />
        )
      })}
    </svg>
  )
}
