import { Popover } from "@base-ui/react/popover"
import { Seal } from "@letterati/react"
import { cn } from "cn"
import { SmilePlus } from "lucide-react"
import { useRef, useState } from "react"

import { Emoji } from "@/emoji-picker"
import { hasEmoji, inColour } from "@/lib/emoji"
import { touch } from "@/lib/look"
import type { Person } from "@/lib/mention"
import { portraitOf } from "@/lib/portrait"
import { useProfile } from "@/lib/profile"
import { ownOf, type Side } from "@/lib/reactions"
import { pieces, type Stuck } from "@/lib/stickers"
import { m } from "@/paraglide/messages"
import { Inline } from "@/sticker"
import { Button } from "@/ui/button"

/** Puts an emoji of the user's on a message, or takes it back. A custom one comes with its
 * picture. */
export type Press = (emoji: string, on: boolean, picture?: Stuck) => void

/** What is on a message: a chip for each who has something on it. What is in the user's
 * they take back by pressing it, and what is in another's they put on it as well. */
export function Reactions({
  sides,
  failed,
  who,
  react,
}: {
  sides: Side[]
  /** What the user pressed last did not work. */
  failed: boolean
  who(id: string): Person
  /** Left out where the user can only look at them. */
  react?: Press
}) {
  const you = useProfile()?.name || m.reply_you()
  const own = ownOf(sides)
  const pictures = sides.flatMap((s) => s.files ?? [])
  return (
    // What was said is read out as it comes, and this is no part of it.
    <div aria-live="off" className="flex flex-wrap gap-1 in-[.lt-message--own]:justify-end">
      {sides.map(({ agentId, emoji }) => {
        const by = agentId ? portraitOf(who(agentId)) : { name: you }
        const whose = agentId ? m.reactions_by({ name: by.name }) : m.reactions_yours()
        return (
          <fieldset
            key={agentId}
            aria-label={whose}
            title={whose}
            className={cn(
              // Round at its ends, also where it has a second line.
              "flex max-w-full min-w-0 rounded-[1rem] border py-px pr-1 pl-0.75",
              agentId ? "bg-background" : "border-primary/40 bg-primary/10",
            )}
          >
            <Seal {...by} size={18} className="my-0.75 pointer-coarse:my-1.25" />
            <div className="flex min-w-0 flex-wrap font-emoji text-sm leading-none">
              {emoji.map((e) => {
                const [one] = pieces(e, pictures)
                const custom = typeof one === "object" ? one : undefined
                const name = custom?.text || custom?.file?.sticker?.name
                const shows = custom ? <Inline of={custom} /> : inColour(e)
                const called = custom ? name || m.custom_emoji() : inColour(e)
                const on = hasEmoji(own, e)
                return react ? (
                  <button
                    key={e}
                    type="button"
                    aria-label={(agentId ? m.reaction_add : m.reaction_remove)({ emoji: called })}
                    aria-disabled={!!agentId && on}
                    onClick={() => {
                      if (!agentId) react(e, false)
                      else if (!on) react(e, true, custom?.file)
                    }}
                    className={cn(
                      "relative grid h-6 min-w-6 touch-manipulation place-items-center rounded-full outline-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:h-7 pointer-coarse:min-w-8 pointer-coarse:after:absolute pointer-coarse:after:-inset-y-2",
                      agentId ? !on && "hover:bg-muted" : "hover:bg-primary/15",
                    )}
                  >
                    {shows}
                  </button>
                ) : (
                  <span key={e} className="grid h-6 min-w-6 place-items-center pointer-coarse:h-7">
                    {shows}
                  </span>
                )
              })}
            </div>
          </fieldset>
        )
      })}
      {failed && (
        <p role="alert" className="label basis-full text-stuck in-[.lt-message--own]:text-right">
          {m.models_failed()}
        </p>
      )}
    </div>
  )
}

/** Opens every emoji there is. Choosing one puts it on the message, or takes it back where
 * the user has it. */
export function ReactButton({
  conversationId,
  sides,
  react,
}: {
  conversationId: string
  sides: Side[]
  react: Press
}) {
  const [open, setOpen] = useState(false)
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger
        render={
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={m.react()}
            aria-live="off"
            className="text-muted-foreground [&_svg]:size-3.5!"
          />
        }
      >
        <SmilePlus />
      </Popover.Trigger>
      <Choice {...{ conversationId, sides, react }} close={() => setOpen(false)} />
    </Popover.Root>
  )
}

interface Place {
  x: number
  y: number
}

/** The same without a button, at a place in the window. */
export function ReactPopup({
  at,
  close,
  ...of
}: {
  conversationId: string
  sides: Side[]
  react: Press
  at: Place
  close(): void
}) {
  return (
    <Popover.Root open onOpenChange={(open) => !open && close()}>
      <Choice {...of} at={at} close={close} />
    </Popover.Root>
  )
}

function Choice({
  conversationId,
  sides,
  react,
  at,
  close,
}: {
  conversationId: string
  sides: Side[]
  react: Press
  at?: Place
  close(): void
}) {
  const popup = useRef<HTMLDivElement>(null)
  const search = useRef<HTMLInputElement>(null)
  /** Whether a key was used last: with those one goes on where one was. */
  const keys = useRef(false)
  const own = ownOf(sides)
  return (
    <Popover.Portal>
      <Popover.Positioner
        anchor={at && { getBoundingClientRect: () => new DOMRect(at.x, at.y) }}
        align={at && "start"}
        sideOffset={4}
        collisionPadding={8}
        className="isolate z-50"
      >
        <Popover.Popup
          ref={popup}
          aria-label={m.emoji_choose()}
          // With a finger the keyboard would cover what one came to see.
          initialFocus={touch ? popup : search}
          finalFocus={() => keys.current}
          onKeyDownCapture={() => {
            keys.current = true
          }}
          onPointerDownCapture={() => {
            keys.current = false
          }}
          // It goes to the other side of the message rather than shrink to nothing.
          className="h-[min(24rem,var(--available-height))] min-h-[min(18rem,45dvh)] max-w-[calc(100vw-1rem)] overflow-hidden bg-popover text-popover-foreground shadow-md outline-none"
        >
          <Emoji
            conversationId={conversationId}
            chosen={own}
            searchRef={search}
            choose={(emoji, picture) => {
              close()
              react(emoji, !hasEmoji(own, emoji), picture)
            }}
          />
        </Popover.Popup>
      </Popover.Positioner>
    </Popover.Portal>
  )
}
