import { cn } from "cn"
import { type KeyboardEvent, type ReactNode, useSyncExternalStore } from "react"

/** Where a list and what is chosen in it fit beside each other, with the side. The same as
 * Tailwind's lg. */
const two = matchMedia("(width >= 64rem)")
/** And where a third column does. It is where the classes below have it. */
const three = matchMedia("(width >= 88rem)")

const watch = (changed: () => void) => {
  two.addEventListener("change", changed)
  three.addEventListener("change", changed)
  return () => {
    two.removeEventListener("change", changed)
    three.removeEventListener("change", changed)
  }
}

/** How many columns there is room for. */
export const useColumns = () =>
  useSyncExternalStore(watch, () => (three.matches ? 3 : two.matches ? 2 : 1))

/** A page to look into something that is made of many parts: what there is, one of them,
 * and what is in that, each to the right of what it was chosen in. A wide screen has them
 * all at once, and none has to be scrolled away for another. With room for two, the third
 * lies over the second. With less they are one below the other, and there is no third:
 * what is in something stands where it was chosen. */
export const Columns = ({ head, children }: { head: ReactNode; children: ReactNode }) => (
  <div className="grid min-h-0 grid-cols-[minmax(0,1fr)] gap-8 lg:h-full lg:grid-rows-[auto_minmax(0,1fr)] lg:gap-0">
    {head}
    <div className="grid min-h-0 grid-cols-[minmax(0,1fr)] gap-8 lg:grid-cols-[clamp(16rem,17vw,20rem)_minmax(0,1fr)] lg:grid-rows-[minmax(0,1fr)] lg:gap-0 min-[88rem]:grid-cols-[clamp(16rem,17vw,20rem)_minmax(0,6fr)_minmax(0,7fr)]">
      {children}
    </div>
  </div>
)

/** One of them. What it is headed by stays while the rest scrolls. */
export function Column({
  label,
  head,
  place,
  className,
  children,
  ...rest
}: {
  label: string
  head?: ReactNode
  place: 1 | 2 | 3
  /** Another lies over it. */
  inert?: boolean
  "aria-busy"?: boolean
  /** Of what scrolls. */
  className?: string
  children: ReactNode
  onKeyDown?(event: KeyboardEvent): void
}) {
  return (
    <section
      aria-label={label}
      className={cn(
        "flex min-h-0 min-w-0 flex-col lg:row-start-1",
        place === 1 && "lg:col-start-1",
        place === 2 && "lg:col-start-2 lg:border-l",
        place === 3 && "z-10 bg-background lg:col-start-2 lg:border-l min-[88rem]:col-start-3",
      )}
      {...rest}
    >
      {head && <div className="shrink-0 lg:border-b">{head}</div>}
      <div className={cn("min-h-0 flex-1 lg:overflow-y-auto", className)}>{children}</div>
    </section>
  )
}

let held: ReturnType<typeof setTimeout> | undefined

/** The arrows go from line to line of the list they are pressed in, which are those with a
 * `data-line`, and choose the one they come to where one sees at once what is in it. While
 * a key is held down only the last of them is chosen: each may ask the core for something,
 * and a browser takes only so many addresses in a while. */
export function walk(event: KeyboardEvent, choose: boolean) {
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
  const lines = [...event.currentTarget.querySelectorAll<HTMLElement>("[data-line]")]
  const at = lines.indexOf(document.activeElement as HTMLElement)
  if (at < 0) return
  const to = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: lines.length - 1 }[event.key]
  if (to === undefined) return
  event.preventDefault()
  const next = lines[to]
  next?.focus()
  clearTimeout(held)
  if (!choose) return
  if (event.repeat) held = setTimeout(() => next?.click(), 150)
  else next?.click()
}
