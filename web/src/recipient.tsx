import { Seal } from "@letterati/react"
import { ArrowLeftRight, ChevronDown } from "lucide-react"
import { type RefObject, useEffect, useRef, useState } from "react"

import { touch } from "@/lib/look"
import type { Person } from "@/lib/mention"
import { portraitOf } from "@/lib/portrait"
import { m } from "@/paraglide/messages"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"

const look =
  "ui -ml-1.5 flex h-8 min-w-0 touch-manipulation items-center gap-1 rounded-sm px-1.5 outline-none enabled:hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring max-md:h-11 pointer-coarse:h-11"

/** Whom the words go to that name nobody, over the place where they are written.
 * Of two, pressing it takes the other one; of more, one is chosen. */
export function Recipient({
  people,
  now,
  field,
  pick,
}: {
  people: Person[]
  now: Person
  field: RefObject<HTMLTextAreaElement | null>
  pick(who: Person): void
}) {
  /** What was done, for whoever does not see it. */
  const [told, setTold] = useState("")
  /** Whether one was writing as the menu opened. */
  const writing = useRef(false)
  function take(who: Person) {
    pick(who)
    setTold(m.room_speaks_to({ name: who.name }))
  }

  useEffect(() => {
    function next(event: KeyboardEvent) {
      const { altKey, ctrlKey, metaKey, isComposing, key, code, target } = event
      // With Alt a key may type another sign, and on some keyboards / is elsewhere.
      if (!altKey || ctrlKey || metaKey || isComposing || (key !== "/" && code !== "Slash")) return
      if (target instanceof Element && target.closest("[role=dialog]")) return
      event.preventDefault()
      const at = people.findIndex((p) => p.id === now.id)
      const who = [...people.slice(at + 1), ...people.slice(0, at)].find((p) => !p.away)
      if (who) take(who)
    }
    window.addEventListener("keydown", next)
    return () => window.removeEventListener("keydown", next)
  })

  const inside = (
    <>
      <span className="shrink-0 text-muted-foreground">{m.room_to()}</span>
      <span className="ui-strong truncate">{now.name}</span>
    </>
  )
  const other = people.length === 2 ? people.find((p) => p.id !== now.id) : undefined
  return (
    <div className="flex min-w-0">
      {other ? (
        <button
          type="button"
          aria-label={m.room_switch({ name: now.name, other: other.name })}
          aria-keyshortcuts="Alt+/"
          disabled={other.away}
          className={look}
          // The field keeps the focus, and a phone its keyboard.
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => {
            take(other)
            if (!touch) field.current?.focus({ preventScroll: true })
          }}
        >
          {inside}
          {!other.away && (
            <ArrowLeftRight className="ml-0.5 size-3.5 shrink-0 text-muted-foreground" />
          )}
        </button>
      ) : (
        <DropdownMenu>
          <DropdownMenuTrigger
            aria-keyshortcuts="Alt+/"
            className={look}
            onPointerDown={() => {
              writing.current = document.activeElement === field.current
            }}
          >
            {inside}
            <ChevronDown className="size-3.5 shrink-0 text-muted-foreground" />
          </DropdownMenuTrigger>
          <DropdownMenuContent
            align="start"
            side="top"
            className="w-56"
            // With a finger that would bring up the keyboard, unless it was there.
            finalFocus={() => (touch && !writing.current ? true : field.current)}
          >
            <DropdownMenuRadioGroup
              value={now.id}
              onValueChange={(id: string) => take(people.find((p) => p.id === id)!)}
            >
              {people.map((who) => (
                <DropdownMenuRadioItem
                  key={who.id}
                  value={who.id}
                  disabled={who.away}
                  closeOnClick
                  className="gap-2.5 pointer-coarse:min-h-11"
                >
                  <Seal {...portraitOf(who)} size={22} />
                  <span className="truncate">{who.name}</span>
                </DropdownMenuRadioItem>
              ))}
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      )}
      <output className="sr-only">{told}</output>
    </div>
  )
}
