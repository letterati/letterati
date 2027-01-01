import { cn } from "cn"
import {
  type KeyboardEvent,
  memo,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react"

import { Coloured, useColours } from "@/coloured"
import { most, type Row } from "@/lib/diff"
import type { Piece } from "@/lib/shiki"
import { m } from "@/paraglide/messages"

/** The height of a line that takes one, for those that are not there yet. */
const high = 20

/** The Tab key stops at the numbers once, and the arrows go through them. */
function keys(event: KeyboardEvent<HTMLElement>) {
  const by = { ArrowDown: 1, ArrowUp: -1 }[event.key]
  if (!by || !(event.target instanceof HTMLButtonElement)) return
  event.preventDefault()
  const all = [...event.currentTarget.querySelectorAll<HTMLButtonElement>("button")]
  all[all.indexOf(event.target) + by]?.focus()
}

/** The lines of a file or of a diff, with their numbers. A number quotes its line.
 * What is far from the screen is put there once one comes near it, or a file of some
 * thousand lines would hold up the page. */
export const Rows = memo(function Rows({
  rows,
  path,
  quote,
  line,
}: {
  rows: Row[]
  /** The file they are of, whose name says in which language it is. */
  path: string
  quote?(row: Row): void
  /** The one to go to, which stands out from then on. */
  line?: { at: number }
}) {
  const parts = useMemo(() => {
    const all: Row[][] = []
    for (let i = 0; i < rows.length; i += most) all.push(rows.slice(i, i + most))
    return all
  }, [rows])
  const colours = useColours(rows, path)
  const digits = String(rows.reduce((n, r) => Math.max(n, r.at), 0)).length
  const signs = rows.some((r) => r.sign !== " ")

  return (
    // oxlint-disable-next-line jsx-a11y/no-static-element-interactions -- the keys are those of the buttons within
    <div
      className="code py-1.5 [tab-size:4]"
      style={{ "--digits": `${Math.max(digits, 2) + 2}ch` } as object}
      onKeyDown={keys}
    >
      {parts.map((part, i) => (
        <Part
          // oxlint-disable-next-line react/no-array-index-key -- a part is known by its place
          key={i}
          rows={part}
          colours={colours[i]}
          first={i === 0}
          signs={signs}
          quote={quote}
          line={line && part.some((r) => r.at === line.at) ? line : undefined}
        />
      ))}
    </div>
  )
})

const looks: Partial<Record<Row["sign"], { row: string; sign: string }>> = {
  "+": { row: "bg-added/10", sign: "text-added" },
  "-": { row: "bg-removed/10", sign: "text-removed" },
}

/** Drawn anew only with colours of its own, not with those of every other part. */
const Part = memo(function Part({
  rows,
  colours,
  first,
  signs,
  quote,
  line,
}: {
  rows: Row[]
  colours?: Piece[][]
  first: boolean
  signs: boolean
  quote?(row: Row): void
  line?: { at: number }
}) {
  const place = useRef<HTMLDivElement>(null)
  const [there, setThere] = useState(first)
  if (line && !there) setThere(true)
  // Once for each time that somebody comes for it: what they scroll to after that stays.
  const wanted = useRef<HTMLDivElement>(null)
  const went = useRef<typeof line>(undefined)
  useLayoutEffect(() => {
    if (!line || went.current === line) return
    went.current = line
    wanted.current?.scrollIntoView({ block: "center" })
  }, [line])
  useEffect(() => {
    if (there) return
    const near = new IntersectionObserver(
      (seen) => seen.some((e) => e.isIntersecting) && setThere(true),
      { rootMargin: "1200px 0px" },
    )
    near.observe(place.current!)
    return () => near.disconnect()
  }, [there])
  if (!there) return <div ref={place} style={{ height: rows.length * high }} />
  const reached = rows.findIndex((r) => r.at > 0)
  return rows.map(({ sign, text, at }, i) => {
    if (at === 0)
      return (
        // oxlint-disable-next-line react/no-array-index-key -- a line is known by its place
        <p key={i} className="truncate px-3 py-1 text-muted-foreground">
          {sign === "@" ? `⋯ ${text}` : text}
        </p>
      )
    const look = looks[sign]
    return (
      <div
        // oxlint-disable-next-line react/no-array-index-key -- a line is known by its place
        key={i}
        ref={at === line?.at ? wanted : undefined}
        className={cn(
          "group/line grid pr-3",
          signs
            ? "grid-cols-[var(--digits)_2ch_minmax(0,1fr)]"
            : "grid-cols-[calc(var(--digits)+1ch)_minmax(0,1fr)]",
          look?.row,
          at === line?.at && "bg-accent",
        )}
      >
        <button
          type="button"
          disabled={!quote}
          tabIndex={first && i === reached ? 0 : -1}
          aria-label={(sign === "-" ? m.work_quote_removed : m.work_quote)({ line: at })}
          onClick={() => quote?.({ sign, text, at })}
          className={cn(
            "self-stretch text-right text-muted-foreground tabular-nums outline-none select-none enabled:group-hover/line:text-foreground enabled:hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset",
            "flex justify-end",
            signs ? "pr-[1ch]" : "pr-[2ch]",
          )}
        >
          {at}
        </button>
        {signs && (
          <span aria-hidden className={cn("select-none", look?.sign)}>
            {sign === "-" ? "−" : sign}
          </span>
        )}
        <span className="wrap-anywhere whitespace-pre-wrap">
          <Coloured pieces={colours?.[i]}>{text || "\n"}</Coloured>
        </span>
      </div>
    )
  })
})
