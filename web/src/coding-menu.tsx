import { Popover } from "@base-ui/react/popover"
import { cn } from "cn"
import { ChevronDown } from "lucide-react"
import { type ReactNode, useState } from "react"

import { Button } from "@/ui/button"

/** A word at the foot of the box one writes in, and what opens from it. */
export function Menu({
  label,
  shows,
  gives,
  below,
  open: asked,
  onOpen,
  onOpenChange,
  className,
  children,
}: {
  label: string
  shows: ReactNode
  /** What it shows may be long, and gives way. */
  gives?: boolean
  /** It opens downwards where there is this much room, in pixels, and leaves
   * free what stands above. */
  below?: number
  /** For a page that opens it by itself. */
  open?: boolean
  onOpen?(): void
  onOpenChange?(open: boolean): void
  className?: string
  children: ReactNode
}) {
  const [own, setOwn] = useState(false)
  const [trigger, setTrigger] = useState<HTMLButtonElement | null>(null)
  const open = asked ?? own
  const room = open && trigger ? innerHeight - trigger.getBoundingClientRect().bottom : 0
  const down = !!below && room >= below
  return (
    <Popover.Root
      open={open}
      onOpenChange={(to) => {
        setOwn(to)
        onOpenChange?.(to)
        if (to) onOpen?.()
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
        <ChevronDown className="size-3.5 text-muted-foreground" />
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner
          side={down ? "bottom" : "top"}
          align="start"
          sideOffset={down ? 16 : 6}
          collisionAvoidance={{ side: "none" }}
          className="z-50"
        >
          <Popover.Popup
            aria-label={label}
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
