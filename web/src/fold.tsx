import { type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { type ReactNode, useState } from "react"

import { when } from "@/lib/when"
import { lineOf, pressable } from "@/page"

/** A line that opens what stands below it, which is not read before. */
export function Fold({
  label,
  at,
  children,
}: {
  label: string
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
        className={cn(lineOf, pressable, "w-full flex-nowrap text-left")}
      >
        <span className="flex min-w-0 items-center gap-2">
          <ChevronRight
            className={cn("size-4 shrink-0 text-muted-foreground", shown && "rotate-90")}
          />
          <span className="min-w-0 wrap-anywhere">{label}</span>
        </span>
        {at && (
          <span className="label shrink-0 text-muted-foreground">{when(timestampMs(at))}</span>
        )}
      </button>
      {shown && <div className="border-t">{children}</div>}
    </div>
  )
}
