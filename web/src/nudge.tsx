import { cn } from "cn"
import { type MouseEvent, useRef, useState } from "react"

import type { Person } from "@/lib/mention"
import { m } from "@/paraglide/messages"

/** Within this one means both clicks together. */
const together = 400

const still = matchMedia("(prefers-reduced-motion: reduce)")

/** What a click on a portrait does. The second of two, or a key, nudges, and the
 * portrait shakes; one alone does `once`, since it is easily made by mistake. */
export function useNudge(nudge: () => void, once?: () => void) {
  const last = useRef(-Infinity)
  return ({ detail, timeStamp, currentTarget }: MouseEvent<HTMLElement>) => {
    // A key has no second click that would come by itself.
    if (detail > 0 && timeStamp - last.current > together) {
      last.current = timeStamp
      once?.()
      return
    }
    last.current = -Infinity
    nudge()
    if (still.matches) return
    // It is in what is clicked, or lies below it.
    const face =
      currentTarget.querySelector(".lt-seal") ??
      currentTarget.parentElement!.querySelector(".lt-seal")
    face?.animate(
      ["none", "translateY(2px) rotate(-9deg)", "rotate(7deg)", "rotate(-4deg)", "none"].map(
        (transform) => ({ transform }),
      ),
      { duration: 420, easing: "ease-out" },
    )
  }
}

/** Lies over the portrait beside what somebody said, in a box that is
 * `relative` and begins with that portrait: two clicks nudge them. One does
 * nothing, since it is easily made by mistake. */
export function Nudge({
  who,
  nudge,
  reached,
  className,
}: {
  who: Person
  nudge(id: string): Promise<unknown>
  /** Whether the Tab key stops here. One portrait of each is enough. */
  reached: boolean
  className?: string
}) {
  const [failed, setFailed] = useState(false)
  const click = useNudge(() => {
    setFailed(false)
    nudge(who.id).catch(() => setFailed(true))
  })
  return (
    <>
      <button
        type="button"
        aria-label={m.room_nudge({ name: who.name })}
        // What was said is read out as it comes, and this is no part of it.
        aria-live="off"
        tabIndex={reached ? 0 : -1}
        onMouseDown={(e) => e.preventDefault()}
        onClick={click}
        className={cn(
          "absolute -top-1 -left-1 z-10 size-8 cursor-default touch-manipulation rounded-full outline-none select-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:-top-2.5 pointer-coarse:-left-2.5 pointer-coarse:size-11",
          className,
        )}
      />
      {failed && (
        <p role="alert" className="label pl-8 text-stuck">
          {m.models_failed()}
        </p>
      )}
    </>
  )
}
