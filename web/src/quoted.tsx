import { cn } from "cn"

import { plain } from "@/lib/plain"
import type { Quote } from "@/lib/quote"
import { m } from "@/paraglide/messages"

/** A path that gives way at its beginning, since its end tells more. */
export const Path = ({ className, children }: { className?: string; children: string }) => (
  <span title={plain(children)} className={cn("truncate text-left [direction:rtl]", className)}>
    <bdi dir="ltr">{plain(children)}</bdi>
  </span>
)

/** The line of a file that words are about, over them. */
export const Quoted = ({
  of: { path, line, text, removed },
  className,
}: {
  of: Quote
  className?: string
}) => (
  <blockquote
    aria-label={(removed ? m.quoted_removed : m.quoted)({ path: plain(path), line })}
    className={cn("grid min-w-0 grid-cols-[minmax(0,1fr)] border-l-2 pl-2.5 text-left", className)}
  >
    <span className="label flex min-w-0 text-muted-foreground">
      <Path>{path}</Path>
      <span className="shrink-0 tabular-nums">:{line}</span>
      {removed && <span className="ml-2 shrink-0">{m.file_deleted()}</span>}
    </span>
    {text.trim() && <code className="code truncate">{plain(text.trim())}</code>}
  </blockquote>
)
