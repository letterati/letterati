import { useRouter } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft } from "lucide-react"
import {
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
  useEffect,
  useRef,
  useSyncExternalStore,
} from "react"

import { Button } from "@/ui/button"

declare module "@tanstack/react-router" {
  interface HistoryState {
    /** The page before this one is the same without the text that lies over it. */
    text?: boolean
  }
}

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
  <Under head={head}>
    <div className="grid min-h-0 grid-cols-[minmax(0,1fr)] gap-8 lg:grid-cols-[clamp(16rem,17vw,20rem)_minmax(0,1fr)] lg:grid-rows-[minmax(0,1fr)] lg:gap-0 min-[88rem]:grid-cols-[clamp(16rem,17vw,20rem)_minmax(0,6fr)_minmax(0,7fr)]">
      {children}
    </div>
  </Under>
)

/** A page to read something that has been other things before: what there is, one of them,
 * and what that has been. The last is a list, too, so it is narrow and stands beside the
 * text sooner than a third column does; with less room it is below the text. */
export const WithPast = ({ head, children }: { head?: ReactNode; children: ReactNode }) => (
  <Under head={head}>
    <div className="grid min-h-0 grid-cols-[minmax(0,1fr)] gap-8 lg:grid-cols-[clamp(16rem,17vw,20rem)_minmax(0,1fr)] lg:grid-rows-[minmax(0,2fr)_minmax(0,1fr)] lg:gap-0 min-[80rem]:grid-cols-[clamp(16rem,17vw,20rem)_minmax(0,1fr)_clamp(14rem,16vw,20rem)] min-[80rem]:grid-rows-[minmax(0,1fr)]">
      {children}
    </div>
  </Under>
)

/** A page to read one of the things there are: these, and what is in the one. */
export const WithList = ({ head, children }: { head?: ReactNode; children: ReactNode }) => (
  <Under head={head}>
    <div className="grid min-h-0 grid-cols-[minmax(0,1fr)] gap-8 lg:grid-cols-[clamp(16rem,17vw,20rem)_minmax(0,1fr)] lg:grid-rows-[minmax(0,1fr)] lg:gap-0">
      {children}
    </div>
  </Under>
)

/** A page to look over many things, which need the room, with what belongs beside them: one
 * of them closely, or what of them is over. */
export const Beside = ({
  first,
  children,
}: {
  /** What belongs to them comes first, since it is what the page is about. */
  first?: boolean
  children: ReactNode
}) => (
  <Under>
    <div
      className={cn(
        "grid min-h-0 grid-cols-[minmax(0,1fr)] gap-8 lg:grid-rows-[minmax(0,1fr)] lg:gap-0",
        first
          ? "lg:grid-cols-[clamp(20rem,30vw,36rem)_minmax(0,1fr)]"
          : "lg:grid-cols-[minmax(0,1fr)_clamp(20rem,30vw,36rem)]",
      )}
    >
      {children}
    </div>
  </Under>
)

/** The same where they are a table, which needs still more of the room: what they come to
 * stands over it until there is enough for both, and then all of it scrolls as one. */
export const Tabled = ({ children }: { children: ReactNode }) => (
  <Under>
    <div className="grid min-h-0 grid-cols-[minmax(0,1fr)] gap-8 lg:auto-rows-max lg:gap-0 lg:overflow-y-auto min-[88rem]:grid-cols-[minmax(0,1fr)_clamp(20rem,30vw,36rem)] min-[88rem]:grid-rows-[minmax(0,1fr)] min-[88rem]:overflow-hidden">
      {children}
    </div>
  </Under>
)

const Under = ({ head, children }: { head?: ReactNode; children: ReactNode }) => (
  <div
    className={cn(
      "grid min-h-0 grid-cols-[minmax(0,1fr)] gap-8 lg:h-full lg:gap-0",
      head ? "lg:grid-rows-[auto_minmax(0,1fr)]" : "lg:grid-rows-[minmax(0,1fr)]",
    )}
  >
    {head}
    {children}
  </div>
)

const places = {
  1: "lg:col-start-1 lg:row-start-1",
  2: "lg:col-start-2 lg:row-start-1 lg:border-l",
  3: "z-10 bg-background lg:col-start-2 lg:row-start-1 lg:border-l min-[88rem]:col-start-3",
  /** The table and what it comes to, of `Tabled`. */
  table: "min-[88rem]:col-start-1 min-[88rem]:row-start-1",
  sum: "max-[88rem]:order-first lg:max-[88rem]:border-b min-[88rem]:col-start-2 min-[88rem]:row-start-1 min-[88rem]:border-l",
  /** The list and what one of it has been, of `WithPast`. */
  kept: "lg:col-start-1 lg:row-span-2 lg:row-start-1 min-[80rem]:row-span-1",
  past: "lg:col-start-2 lg:row-start-2 lg:border-t lg:border-l min-[80rem]:col-start-3 min-[80rem]:row-start-1 min-[80rem]:border-t-0",
}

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
  place: keyof typeof places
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
      className={cn("flex min-h-0 min-w-0 flex-col", places[place])}
      {...rest}
    >
      {head && <div className="shrink-0 lg:border-b">{head}</div>}
      <div className={cn("min-h-0 flex-1 lg:overflow-y-auto", className)}>{children}</div>
    </section>
  )
}

/** Brings a line of a column into sight, and moves nothing but that column. */
export function center(box: HTMLElement | null | undefined, one?: HTMLElement | null) {
  if (!box || !one) return
  const { top, height } = one.getBoundingClientRect()
  const { top: from, height: room } = box.getBoundingClientRect()
  box.scrollTop += top - from - Math.max((room - height) / 2, 0)
}

/** How to go to an address that differs only in what the third column has. Where that lies
 * over the second it is a page to go back from. */
export const stepTo = (columns: number, opens: boolean) => ({
  replace: columns !== 2 || !opens,
  state: { text: columns === 2 && opens },
  resetScroll: false,
})

/** The third column where it lies over the second: how it is closed, and that whoever closes
 * it goes on at the line that led to it. chosen is the `data-line` of that. */
export function useOver(
  chosen: string | number | undefined,
  list: RefObject<HTMLElement | null>,
  leave: () => void,
) {
  const router = useRouter()
  const covered = useColumns() === 2 && chosen !== undefined
  const from = useRef<string | number>(undefined)
  useEffect(() => {
    if (covered) from.current = chosen
    else if (from.current !== undefined) {
      if (document.activeElement === document.body)
        list.current
          ?.querySelector<HTMLElement>(`[data-line="${from.current}"]`)
          ?.focus({ preventScroll: true })
      from.current = undefined
    }
  }, [covered, chosen, list])
  const close = () => (router.state.location.state.text ? router.history.back() : leave())
  return { covered, close }
}

/** The way back from it. */
export function Back({ label, close }: { label: string; close(): void }) {
  const button = useRef<HTMLButtonElement>(null)
  useEffect(() => button.current?.focus({ preventScroll: true }), [])
  return (
    <Button
      ref={button}
      variant="ghost"
      size="icon"
      aria-label={label}
      className="-ml-2 pointer-coarse:size-11"
      onClick={() => close()}
    >
      <ArrowLeft />
    </Button>
  )
}

/** How a line of a list looks that can be chosen. */
export const lit = (chosen: boolean) => (chosen ? "bg-sidebar-accent" : "hover:bg-muted")
export const ringed =
  "outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"

let held: ReturnType<typeof setTimeout> | undefined

/** The arrows go from line to line of the list they are pressed in, which are those with a
 * `data-line`, and choose the one they come to where one sees at once what is in it, but for
 * one that opens and closes. While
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
  // At the end the last one is still to be chosen, though the key is held on.
  if (!next) return
  next.focus()
  clearTimeout(held)
  if (!choose || next.ariaExpanded !== null) return
  if (event.repeat) held = setTimeout(() => next.click(), 150)
  else next.click()
}
