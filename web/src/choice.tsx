import { Seal } from "@letterati/react"
import { cn } from "cn"
import type { RefObject } from "react"

import type { Person } from "@/lib/mention"

/** How large each portrait is where so many are chosen. */
const sizes = [56, 100, 84, 72]

/** Those who can be asked into a room, in a row. Nobody of them leads: whoever
 * is chosen lights up in their place and goes out there, so neither the order
 * nor the room each one has ever changes. */
export function Choice({
  label,
  people,
  chosen,
  barred,
  portrait,
  choose,
}: {
  label: string
  people: Person[]
  /** All who are chosen, those in other rows too. */
  chosen: string[]
  /** Whether somebody cannot come to those who are chosen. They can still be
   * pressed, for that is how one finds out why. */
  barred?(id: string): boolean
  /** Where somebody's portrait stands, for the light. */
  portrait(id: string): RefObject<HTMLSpanElement | null>
  /** Somebody was pressed, who may be chosen already. `pointed` says that it
   * was not done with the keyboard. */
  choose(id: string, pointed: boolean): void
}) {
  const large = sizes[chosen.length] ?? 60
  return (
    <fieldset
      aria-label={label}
      // As wide as the screen on a phone, so that four stand beside each other.
      className="flex max-w-168 flex-wrap justify-center max-md:-mx-3.5"
    >
      {people.map(({ id, name, hue, mark }) => {
        const on = chosen.includes(id)
        const dim = !!barred?.(id)
        return (
          <button
            key={id}
            type="button"
            aria-pressed={on}
            aria-disabled={dim || undefined}
            aria-label={name}
            onClick={(e) => choose(id, e.detail > 0)}
            className="group relative flex h-27 w-22 items-center justify-center outline-none max-md:h-26 max-md:w-21.5"
          >
            {/* The largest is wider than its place, and still in the middle of it. */}
            <span className="flex shrink-0 rounded-full outline-offset-4 outline-ring group-focus-visible:outline-2">
              <Seal
                name={name}
                hue={hue}
                mark={mark}
                size={on ? large : chosen.length > 0 ? 44 : 56}
                filled={on}
                portraitRef={portrait(id)}
                className={cn(dim && "opacity-45")}
              />
            </span>
            {/* The light passes behind it, and the paper keeps it readable. */}
            {!on && (
              <span
                className={cn(
                  "caption absolute max-w-21 truncate bg-background px-1 shadow-[0_0_4px_3px_var(--background)]",
                  dim ? "text-muted-foreground/60" : "text-muted-foreground",
                  chosen.length > 0 ? "top-[calc(50%+27px)]" : "top-[calc(50%+33px)]",
                )}
              >
                {name}
              </span>
            )}
          </button>
        )
      })}
    </fieldset>
  )
}
