import { type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { type ReactNode, useState } from "react"

import { when } from "@/lib/when"
import { lineOf, pressable } from "@/page"

/** A line that opens what stands below it, which is not read before. */
export function Fold({
  label,
  note,
  at,
  children,
}: {
  label: string
  note?: string
  at?: Timestamp
  children: ReactNode
}) {
  const [shown, setShown] = useState(false)
  return (
    <div className="border-t first:border-t-0">
      <button
        type="button"
        aria-expanded={shown}
        onClick={() => setShown(!shown)}
        className={cn(
          lineOf,
          pressable,
          "w-full flex-nowrap text-left",
          // On a phone a note needs all of the width.
          note && "max-sm:flex-col max-sm:items-start",
        )}
      >
        <span className={cn("flex min-w-0 gap-2", note ? "items-start" : "items-center")}>
          <ChevronRight
            className={cn(
              "size-4 shrink-0 text-muted-foreground",
              shown && "rotate-90",
              note && "mt-0.5",
            )}
          />
          <span className="grid min-w-0 gap-0.5 wrap-anywhere">
            {label}
            {note && <span className="caption text-pretty text-muted-foreground">{note}</span>}
          </span>
        </span>
        {at && (
          <span className={cn("label shrink-0 text-muted-foreground", note && "max-sm:pl-6")}>
            {when(timestampMs(at))}
          </span>
        )}
      </button>
      {shown && <div className="border-t">{children}</div>}
    </div>
  )
}
