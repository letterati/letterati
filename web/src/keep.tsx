import { cn } from "cn"
import { Bookmark } from "lucide-react"

import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

/** Keeps a whole exchange with an agent, or no longer. */
export const Keep = ({
  kept,
  stays = false,
  set,
  className,
}: {
  kept: boolean
  /** Whether it is to be seen without pointing at the message, once that is kept. */
  stays?: boolean
  set(on: boolean): void
  className?: string
}) => (
  <Button
    variant="ghost"
    size="icon-xs"
    aria-label={kept ? m.favorite_drop() : m.favorite_keep()}
    // What was said is read out as it comes, and this is no part of it.
    aria-live="off"
    data-stays={(kept && stays) || undefined}
    className={cn(
      "relative [&_svg]:size-3.5! pointer-coarse:after:absolute pointer-coarse:after:-inset-2.5 pointer-coarse:after:-z-1",
      kept ? "text-primary hover:text-primary" : "text-muted-foreground",
      className,
    )}
    onClick={() => set(!kept)}
  >
    <Bookmark className={cn(kept && "fill-current")} />
  </Button>
)
