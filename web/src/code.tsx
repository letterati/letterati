import { cn } from "cn"
import type { ReactNode } from "react"

import { plain } from "@/lib/plain"

/** Something in the type of a terminal, and a word about it. What does not fit
 * is scrolled to within, so that the page stays short, and never wider than
 * the screen. */
export const Block = ({
  title,
  code,
  fromEnd,
  children,
}: {
  title?: string
  code: string
  /** Shows the end first when there is more than fits. */
  fromEnd?: boolean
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
          "flex max-h-80 overflow-y-auto bg-muted",
          fromEnd ? "flex-col-reverse" : "flex-col",
        )}
      >
        <pre className="code shrink-0 px-3 py-2 wrap-anywhere whitespace-pre-wrap">
          {plain(code)}
        </pre>
      </div>
    )}
  </div>
)

const looks: Record<string, string> = {
  "+": "bg-added/10 text-added",
  "-": "bg-removed/10 text-removed",
  "@": "text-muted-foreground",
  "\\": "text-muted-foreground",
}

/** The lines of a diff in runs of the same kind. A run is one piece on the
 * page, or a file of some thousand lines would make it slow. */
export function pieces(diff: string) {
  const all: { sign: string; lines: string[] }[] = []
  for (const line of plain(diff).replace(/\n$/, "").split("\n")) {
    const start = line.charAt(0)
    const sign = start in looks ? start : " "
    const run = all.at(-1)
    if (run?.sign === sign) run.lines.push(line)
    else all.push({ sign, lines: [line] })
  }
  return all
}

export const Diff = ({ children }: { children: string }) => (
  <div className="max-h-120 overflow-y-auto bg-muted py-1">
    <pre className="code wrap-anywhere whitespace-pre-wrap">
      {pieces(children).map(({ sign, lines }, i) => (
        // oxlint-disable-next-line react/no-array-index-key -- a run is known by its place
        <span key={i} className={cn("block px-3", looks[sign])}>
          {lines.join("\n")}
        </span>
      ))}
    </pre>
  </div>
)
