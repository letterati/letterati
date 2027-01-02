import { cn } from "cn"
import {
  type KeyboardEvent,
  type PointerEvent,
  type ReactNode,
  type RefObject,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react"

import { besides, fitting, kept, narrowest } from "@/lib/aside"
import { m } from "@/paraglide/messages"

/** Where the side, the least of a conversation and the least of the pane fit beside
 * each other. The same as Tailwind's lg. */
const wide = matchMedia("(width >= 64rem)")
const watchWide = (changed: () => void) => {
  wide.addEventListener("change", changed)
  return () => wide.removeEventListener("change", changed)
}

export const useWide = () => useSyncExternalStore(watchWide, () => wide.matches)

/** What stands to the right of something, as wide as one draws it, which the device
 * remembers for all there are; or over it. */
export function Side({
  at,
  id,
  label,
  shown = true,
  over = false,
  children,
}: {
  at: RefObject<HTMLElement | null>
  id: string
  label: string
  shown?: boolean
  over?: boolean
  children: ReactNode
}) {
  const [room, setRoom] = useState(0)
  const [drawn, setDrawn] = useState<number>()
  const { width } = kept.use()
  useLayoutEffect(() => {
    // Both stand in this, and share it.
    const box = at.current!.parentElement!
    const measure = () => setRoom(box.clientWidth)
    measure()
    const seen = new ResizeObserver(measure)
    seen.observe(box)
    return () => seen.disconnect()
  }, [at])
  return (
    <aside
      ref={at}
      id={id}
      aria-label={label}
      hidden={!shown}
      data-drawn={drawn !== undefined || undefined}
      style={over ? undefined : { width: fitting(room, drawn ?? width) }}
      className={cn(
        "flex h-full min-h-0 flex-col bg-background",
        over ? "absolute inset-0 z-30" : "relative shrink-0 border-l",
      )}
    >
      {!over && (
        <Edge
          id={id}
          now={fitting(room, drawn ?? width)}
          most={Math.max(narrowest, room - besides)}
          draw={setDrawn}
          set={(to) => {
            setDrawn(undefined)
            kept.change((all) => ({ ...all, width: to }))
          }}
        />
      )}
      {children}
    </aside>
  )
}

/** The edge one draws to make the pane wider or narrower. */
function Edge({
  id,
  now,
  most,
  draw,
  set,
}: {
  id: string
  now: number
  most: number
  draw(width: number | undefined): void
  set(width: number): void
}) {
  const from = useRef<{ x: number; width: number }>(undefined)
  const within = (width: number) => Math.round(Math.min(most, Math.max(narrowest, width)))
  const at = ({ clientX }: PointerEvent) => within(from.current!.width + from.current!.x - clientX)

  function keys(event: KeyboardEvent) {
    const to = {
      ArrowLeft: now + 24,
      ArrowRight: now - 24,
      Home: narrowest,
      End: most,
    }[event.key]
    if (to === undefined) return
    event.preventDefault()
    set(within(to))
  }
  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- one that can be moved is a control
    <div
      // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- an <hr> cannot be moved
      role="separator"
      aria-orientation="vertical"
      aria-label={m.aside_width()}
      aria-controls={id}
      aria-valuenow={now}
      aria-valuemin={narrowest}
      aria-valuemax={most}
      // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- see above
      tabIndex={0}
      className="absolute inset-y-0 -left-1.25 z-10 w-2.5 cursor-col-resize touch-none outline-none after:absolute after:inset-y-0 after:left-1 after:w-0.5 hover:after:bg-ring focus-visible:after:bg-ring active:after:bg-ring pointer-coarse:-left-2.5 pointer-coarse:w-5 pointer-coarse:after:left-2.25"
      onKeyDown={keys}
      onPointerDown={(event) => {
        if (event.button !== 0) return
        // Nothing beside it is to be selected on the way.
        event.preventDefault()
        event.currentTarget.setPointerCapture(event.pointerId)
        from.current = { x: event.clientX, width: now }
      }}
      onPointerMove={(event) => from.current && draw(at(event))}
      onPointerUp={(event) => {
        if (from.current && event.clientX !== from.current.x) set(at(event))
        from.current = undefined
      }}
      onLostPointerCapture={() => {
        from.current = undefined
        draw(undefined)
      }}
    />
  )
}
