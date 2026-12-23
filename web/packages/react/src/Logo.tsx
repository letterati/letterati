import type { CSSProperties, ReactNode } from "react"
import { cx } from "./cx.js"
import { paths as P } from "./paths.js"

type Cut = "display" | "small"

/** The two commas, centred on x, y. */
export function Pair({
  cut = "display",
  x,
  y,
  h,
  r = 0,
}: {
  cut?: Cut
  x: number
  y: number
  h: number
  r?: number
}) {
  return (
    <path
      d={P[cut]}
      fill="currentColor"
      transform={`translate(${x} ${y}) rotate(${r}) scale(${h / 1000}) translate(${-P[`${cut}Box`][0] / 2} -500)`}
    />
  )
}
/** One comma, its ball centred on x, y. Turned, never mirrored: type cannot be. */
export function Sort({
  cut = "sort",
  x,
  y,
  s,
  r = 0,
}: {
  cut?: "sort" | "sortSmall"
  x: number
  y: number
  s: number
  r?: number
}) {
  return (
    <path
      d={P[cut]}
      fill="currentColor"
      transform={`translate(${x} ${y}) rotate(${r}) scale(${s})`}
    />
  )
}

export interface LogoProps {
  kind?: "mark" | "wordmark" | "block" | "lockup" | "open" | "titlepage"
  /** 'auto' picks the cut by height */
  cut?: "auto" | Cut
  /** px */
  height?: number
  /** everything in the text colour */
  mono?: boolean
  /** The dot on the last i, in red. Inside the product, true only while something waits for a person's word. */
  dot?: boolean
  title?: string
  className?: string
  style?: CSSProperties
}
export function Logo({
  kind = "mark",
  cut = "auto",
  height = 40,
  mono = false,
  dot = !mono,
  title = "Letterati",
  className,
  style,
}: LogoProps) {
  const small =
    cut === "small" ||
    (cut === "auto" && height < (kind === "wordmark" || kind === "open" ? 24 : 32))
  const c: Cut = small ? "small" : "display",
    wd = small ? "wordSmall" : "word",
    b = P[`${wd}Box`]
  const svg = (w: number, h: number, body: ReactNode) => (
    <svg
      className={cx("lt-logo", `lt-logo--${kind}`, mono && "lt-logo--mono", className)}
      style={style}
      viewBox={`0 0 ${w} ${h}`}
      height={height}
      width={+((height * w) / h).toFixed(2)}
      role="img"
      aria-label={title}
    >
      {body}
    </svg>
  )
  const word = (t?: string) => (
    <g transform={t}>
      <path d={P[wd]} fill="currentColor" />
      <path className={dot ? "lt-logo-dot" : undefined} d={P[`${wd}Dot`]} fill="currentColor" />
    </g>
  )
  switch (kind) {
    case "wordmark":
      return svg(b[0], b[1], word())
    case "block":
      return svg(
        1000,
        1000,
        <g>
          <rect className="lt-logo-ground" width="1000" height="1000" />
          <g className="lt-logo-figure">
            <Pair cut={c} x={500} y={500} h={small ? 800 : 660} />
          </g>
        </g>,
      )
    case "lockup": {
      const m = P[`${c}Box`][0] * 0.95
      return svg(
        m + 300 + b[0],
        950,
        <g>
          <g className="lt-logo-mark">
            <Pair cut={c} x={m / 2} y={475} h={950} />
          </g>
          {word(`translate(${m + 300} 109)`)}
        </g>,
      )
    }
    case "open": {
      const L = 327,
        x = L + 170,
        w = x + b[0] + 170 + L
      return svg(
        w,
        776,
        <g>
          <g className="lt-logo-mark">
            <Sort x={161} y={300} s={1.42} r={180} />
            <Sort x={w - 161} y={154} s={1.42} />
          </g>
          {word(`translate(${x} 12)`)}
        </g>,
      )
    }
    case "titlepage": {
      const [w, h] = P.capsBox
      return svg(
        w,
        2100 + h,
        <g>
          <Pair x={w / 2} y={780} h={1560} />
          <path d={P.caps} fill="currentColor" transform="translate(0 2100)" />
        </g>,
      )
    }
    default:
      return svg(P[`${c}Box`][0], 1000, <path d={P[c]} fill="currentColor" />)
  }
}
