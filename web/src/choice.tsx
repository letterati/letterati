import { Seal } from "@letterati/react"
import { cn } from "cn"
import type { RefObject } from "react"

import type { Person } from "@/lib/mention"
import { portraitOf } from "@/lib/portrait"

/** Those a room can be opened with, in a row. Whoever is chosen lights up in
 * their place and goes out there, so neither the order nor the room each one has
 * ever changes. They are buttons that stay pressed and not radio buttons, for
 * the one who is chosen can be let go again. */
export function Choice({
  label,
  people,
  about,
  chosen,
  portrait,
  choose,
}: {
  label: string
  people: Person[]
  /** The id of what says that only one can be chosen. */
  about: string
  /** The one who is chosen, who may be in another row. */
  chosen?: string
  /** Where somebody's portrait stands, for the light. */
  portrait(id: string): RefObject<HTMLSpanElement | null>
  /** Somebody was pressed, who may be chosen already. `pointed` says that it
   * was not done with the keyboard. */
  choose(id: string, pointed: boolean): void
}) {
  return (
    <fieldset
      aria-label={label}
      aria-describedby={about}
      // As wide as the screen on a phone, so that four stand beside each other.
      className="flex max-w-168 flex-wrap justify-center max-md:-mx-3.5"
    >
      {people.map((who) => {
        const { id, name } = who
        const on = id === chosen
        return (
          <button
            key={id}
            type="button"
            aria-pressed={on}
            aria-label={name}
            onClick={(e) => choose(id, e.detail > 0)}
            className="group relative flex h-27 w-22 items-center justify-center outline-none max-md:h-26 max-md:w-21.5"
          >
            {/* The largest is wider than its place, and still in the middle of it. */}
            <span className="flex shrink-0 rounded-full outline-offset-4 outline-ring group-focus-visible:outline-2">
              <Seal
                {...portraitOf(who)}
                size={on ? 100 : chosen ? 44 : 56}
                filled={on}
                portraitRef={portrait(id)}
              />
            </span>
            {/* The light passes behind it, and the paper keeps it readable. */}
            {!on && (
              <span
                className={cn(
                  "caption absolute max-w-21 truncate bg-background px-1 text-muted-foreground shadow-[0_0_4px_3px_var(--background)]",
                  chosen ? "top-[calc(50%+27px)]" : "top-[calc(50%+33px)]",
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
