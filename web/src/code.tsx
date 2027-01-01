import { cn } from "cn"
import { Fragment, type ReactNode, useMemo } from "react"

import { Code, Coloured, colourOf, useColours } from "@/coloured"
import { plain } from "@/lib/plain"
import type { Written } from "@/lib/shiki"

/** Something in the type of a terminal, and a word about it. What does not fit
 * is scrolled to within, so that the page stays short, and never wider than
 * the screen. */
export const Block = ({
  title,
  code,
  language,
  fromEnd,
  whole,
  children,
}: {
  title?: string
  code: string
  /** What it is written in, where that is known. */
  language?: string
  /** Shows the end first when there is more than fits. */
  fromEnd?: boolean
  /** It has a place to itself, which scrolls. */
  whole?: boolean
  children?: ReactNode
}) => (
  <div className="grid grid-cols-[minmax(0,1fr)] gap-1.5">
    {(title || children) && (
      <div className="label flex flex-wrap gap-x-3 text-muted-foreground">
        {title && <span>{title}</span>}
        {children && <span>{children}</span>}
      </div>
    )}
    {code && (
      // A reversed column begins scrolled to its end, where a program says what
      // went wrong.
      <div
        className={cn(
          "flex bg-muted",
          !whole && "max-h-80 overflow-y-auto",
          fromEnd ? "flex-col-reverse" : "flex-col",
        )}
      >
        <pre className="code shrink-0 px-3 py-2 wrap-anywhere whitespace-pre-wrap">
          <Code language={language}>{plain(code)}</Code>
        </pre>
      </div>
    )}
  </div>
)

const looks: Record<string, string> = {
  "+": "bg-added/10",
  "-": "bg-removed/10",
  "@": "text-muted-foreground",
  "\\": "text-muted-foreground",
}

const signs: Record<string, string> = { "+": "text-added", "-": "text-removed" }

/** The lines of a diff, each still with its sign, in runs of the same kind. */
export function pieces(diff: string) {
  const all: { sign: string; from: number; lines: string[] }[] = []
  for (const [i, line] of plain(diff).replace(/\n$/, "").split("\n").entries()) {
    const start = line.charAt(0)
    const sign = start in looks ? start : " "
    const run = all.at(-1)
    if (run?.sign === sign) run.lines.push(line)
    else all.push({ sign, from: i, lines: [line] })
  }
  return all
}

/** The diff of a file. Its colours are those of the language, and what was added or
 * taken out is told by the ground and the sign. */
export function Diff({
  path,
  whole,
  children,
}: {
  path: string
  /** It is in a place that scrolls. */
  whole?: boolean
  children: string
}) {
  const runs = useMemo(() => pieces(children), [children])
  const rows = useMemo(
    () =>
      runs.flatMap(({ sign, lines }) =>
        lines.map((line) => ({ sign: sign as Written["sign"], text: line.slice(1) })),
      ),
    [runs],
  )
  const parts = useColours(rows, path)
  return (
    <div className={cn("bg-muted py-1", !whole && "max-h-120 overflow-y-auto")}>
      <pre className="code wrap-anywhere whitespace-pre-wrap">
        {runs.map(({ sign, from, lines }) => (
          <span key={from} className={cn("block px-3", looks[sign])}>
            {/* Without colours a run is one piece on the page, or a file of some
                thousand lines would make it slow. */}
            {colourOf(parts, from)
              ? lines.map((line, i) => (
                  // oxlint-disable-next-line react/no-array-index-key -- a line is known by its place
                  <Fragment key={i}>
                    {i > 0 && "\n"}
                    <span className={signs[sign]}>{line.charAt(0)}</span>
                    <Coloured pieces={colourOf(parts, from + i)}>{line.slice(1)}</Coloured>
                  </Fragment>
                ))
              : lines.join("\n")}
          </span>
        ))}
      </pre>
    </div>
  )
}
