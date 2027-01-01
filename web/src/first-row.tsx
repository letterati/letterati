import { cn } from "cn"
import type { ReactNode, Ref } from "react"

import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** One of the things an agent needs, which are seen to before its letter. */
export const Row = ({
  label,
  ref,
  children,
}: {
  label: string
  ref?: Ref<HTMLElement>
  children: ReactNode
}) => (
  <section
    ref={ref}
    aria-label={label}
    className="grid grid-cols-[minmax(0,1fr)] gap-3 border-t py-5"
  >
    {children}
  </section>
)

/** What it is about, and beside it what there is to choose. */
export const Head = ({ label, children }: { label: ReactNode; children?: ReactNode }) => (
  <div className="ui flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-2">
    {label}
    {children}
  </div>
)

/** A few of which one is chosen, and what that one asks for stands below. */
export const Pick = <T extends string>({
  label,
  value,
  of,
  set,
  className,
}: {
  label: string
  /** None where what it asks for may be shut again. */
  value?: T
  of: readonly (readonly [value: T, name: string])[]
  /** Nothing when the chosen one was pressed again. */
  set(value?: T): void
  className?: string
}) => (
  <ToggleGroup
    aria-label={label}
    variant="outline"
    className={cn("flex-wrap", className)}
    value={value ? [value] : []}
    onValueChange={([next]) => set(next as T | undefined)}
  >
    {of.map(([v, name]) => (
      <ToggleGroupItem key={v} value={v} className="max-md:h-11">
        {name}
      </ToggleGroupItem>
    ))}
  </ToggleGroup>
)
