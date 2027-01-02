import { Popover } from "@base-ui/react/popover"
import { cn } from "cn"
import { ChevronDown } from "lucide-react"
import { type ReactNode, useState } from "react"

import { touch } from "@/lib/look"
import { Button } from "@/ui/button"

/** A word that says what is chosen, at the foot of the box one writes in or in the pane
 * beside a room, and what opens from it to choose something else. */
export function Menu({
  label,
  shows,
  gives,
  below,
  align = "start",
  open: asked,
  onOpenChange,
  className,
  onward,
  children,
}: {
  label: string
  shows: ReactNode
  /** What it shows may be long, and gives way. */
  gives?: boolean
  /** It opens downwards where there is this much room below the box, in
   * pixels, and leaves free what stands above. */
  below?: number
  /** Which of its edges what opens stands at. */
  align?: "start" | "end"
  /** For a page that opens it by itself. */
  open?: boolean
  onOpenChange?(open: boolean): void
  className?: string
  /** Once it is shut one goes on writing, and not back to where it was opened. */
  onward?: boolean
  children: ReactNode
}) {
  const [own, setOwn] = useState(false)
  const [trigger, setTrigger] = useState<HTMLButtonElement | null>(null)
  const open = asked ?? own
  // Below the box, not over what else stands at its foot.
  const from = open && trigger ? trigger.getBoundingClientRect().bottom : 0
  const foot = (open && trigger?.closest("form")?.getBoundingClientRect().bottom) || from
  const down = !!below && innerHeight - foot >= below
  return (
    <Popover.Root
      open={open}
      onOpenChange={(to) => {
        setOwn(to)
        onOpenChange?.(to)
      }}
    >
      <Popover.Trigger
        render={
          <Button
            ref={setTrigger}
            variant="ghost"
            className={cn(
              "gap-1.5 px-2 font-normal max-md:h-11 pointer-coarse:h-11",
              gives ? "min-w-0 shrink" : "shrink-0",
            )}
          />
        }
      >
        <span className="sr-only">{label}</span>
        {shows}
        <ChevronDown
          // On a phone, where it opens upwards, the words need its place.
          className={cn("size-3.5 text-muted-foreground", !below && "max-md:hidden")}
        />
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner
          side={down ? "bottom" : "top"}
          align={align}
          sideOffset={down ? foot - from + 4 : 6}
          collisionPadding={10}
          collisionAvoidance={{ side: "none" }}
          className="z-50"
        >
          <Popover.Popup
            aria-label={label}
            finalFocus={() =>
              (onward && !touch && trigger?.closest("form")?.querySelector("textarea")) || true
            }
            className={cn(
              "flex max-h-[min(var(--available-height),26rem)] w-84 max-w-[calc(100vw-1.75rem)] flex-col bg-popover text-popover-foreground shadow-md outline-none",
              className,
            )}
          >
            {children}
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  )
}
