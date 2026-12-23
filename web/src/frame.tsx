import { cn } from "cn"
import type { ReactNode } from "react"

import { useCore } from "@/lib/core"
import { m } from "@/paraglide/messages"

/** A page, and beside it the side that leads there. On a phone every page has
 * the screen to itself, and the side is one of them. */
export function Frame({
  side,
  listed,
  children,
}: {
  /** None when the page stands alone. */
  side?: ReactNode
  /** On a phone this page is the side. */
  listed: boolean
  children: ReactNode
}) {
  const lost = useCore().state === "lost"
  return (
    <div
      className={cn(
        "relative grid h-dvh grid-cols-[minmax(0,1fr)]",
        side && "md:grid-cols-[256px_minmax(0,1fr)]",
      )}
    >
      {side && <div className="min-h-0 max-md:hidden">{side}</div>}
      <main className={cn("min-h-0 min-w-0", side && "md:border-l")}>{children}</main>
      {/* The side says so itself. */}
      {lost && (!side || !listed) && (
        <output
          className={cn(
            "label absolute bottom-3 left-1/2 z-20 -translate-x-1/2 border bg-card px-3 py-1.5 text-stuck",
            side && "md:hidden",
          )}
        >
          {m.core_lost()}
        </output>
      )}
    </div>
  )
}
