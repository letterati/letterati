import { ContextMenu } from "@base-ui/react/context-menu"
import { cn } from "cn"
import { Bookmark, Copy, Reply, SmilePlus, TextQuote } from "lucide-react"
import {
  type ComponentProps,
  type MouseEvent,
  type SyntheticEvent,
  type TouchEvent,
  useEffect,
  useRef,
  useState,
} from "react"

import { hasEmoji, inColour, recentEmoji, sameEmoji } from "@/lib/emoji"
import { ownOf, type Side } from "@/lib/reactions"
import { customEmoji } from "@/lib/stickers"
import { m } from "@/paraglide/messages"
import { type Press, ReactPopup } from "@/reactions"
import { DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator } from "@/ui/dropdown-menu"

/** What the user can do with a message. What they cannot is left out. */
export interface Doable {
  sides: Side[]
  react?: Press
  answer?(): void
  /** Replies to a part of it. */
  quote?(passage: string): void
  /** What it says; empty when it has no words. */
  text: string
  kept: boolean
  keep?(on: boolean): void
}

/** How a message looks while its menu is open. */
export const held = "data-held:bg-accent data-held:shadow-[0_0_0_8px_var(--accent)]"

/** The paragraph, the item of a list or the like that something in a message is in; nothing
 * where that is all there is to it. */
function passageAt(target: Element, message: Element) {
  const words = target.closest(".message") && message.querySelector<HTMLElement>(".message")
  const found =
    words &&
    (target.closest<HTMLElement>("li, tr, pre") ??
      target.closest<HTMLElement>("p, h3, h4, h5, blockquote"))
  return found && words.contains(found) && found.innerText.trim() !== words.innerText.trim()
    ? found
    : undefined
}

/** Those that are offered at once, after the ones that the user put on messages last. */
const usual = ["👍", "❤️", "😂", "🎉", "👀", "🙏"]
const offered = () =>
  [...recentEmoji().filter((e) => !customEmoji(e)), ...usual]
    .filter((e, i, all) => all.findIndex((other) => sameEmoji(other, e)) === i)
    .slice(0, usual.length)

/** All that is said in a conversation, with a menu for each message, where the pointer is or
 * after a long press. It is one for all of them: a conversation may have a great many. */
export function MessageMenu({
  conversationId,
  of,
  onClickCapture,
  className,
  ...props
}: ComponentProps<"div"> & {
  conversationId: string
  /** What can be done with the message of an event. */
  of(event: string): Doable | undefined
}) {
  const [open, setOpen] = useState(false)
  const [at, setAt] = useState<HTMLElement>()
  const [passage, setPassage] = useState<HTMLElement>()
  const [place, setPlace] = useState<{ x: number; y: number }>()
  const [choosing, setChoosing] = useState(false)
  /** Whether something was selected before the pointer went down: some browsers select the
   * word under it themselves. */
  const selected = useRef(false)
  /** Where the focus belongs once the menu is gone; where one writes, after "Reply". */
  const goesTo = useRef<HTMLElement>(null)
  const now = at && of(at.dataset.event!)
  const { sides = [], react, answer, quote, text, kept, keep } = now ?? {}
  const own = ownOf(sides)

  useEffect(() => {
    if (!at || !(open || choosing)) return undefined
    at.setAttribute("data-held", "")
    return () => at.removeAttribute("data-held")
  }, [at, open, choosing])
  useEffect(() => {
    if (!passage || !open) return undefined
    passage.setAttribute("data-passage", "")
    return () => passage.removeAttribute("data-passage")
  }, [passage, open])

  /** Has the browser's own menu come where that has more to offer: at a link in the text, and
   * with a mouse at a picture and at what is selected. */
  function press(
    e: SyntheticEvent,
    { clientX: x, clientY: y }: { clientX: number; clientY: number },
    byTouch: boolean,
  ) {
    const target = e.target as HTMLElement
    const message = target.closest<HTMLElement>("[data-event]")
    const theirs =
      target.closest('a:not([href^="/files/"]), input, textarea') ??
      (byTouch ? null : target.closest("button"))
    const doable = message && of(message.dataset.event!)
    if (!doable || theirs || (!byTouch && selected.current)) {
      ;(e as unknown as { preventBaseUIHandler(): void }).preventBaseUIHandler()
      e.stopPropagation()
      return
    }
    setAt(message)
    setPassage(doable.quote && passageAt(target, message))
    setPlace({ x, y })
    goesTo.current = null
  }

  /** Does what leads to where one writes, and closes the menu. Left to itself, the menu takes
   * the focus back to the item that was pressed and keeps it until it has faded out: what is
   * typed meanwhile is lost, and a space presses the item again. */
  function writes(e: { preventBaseUIHandler(): void }, go: () => void) {
    e.preventBaseUIHandler()
    go()
    goesTo.current = document.activeElement as HTMLElement
    setOpen(false)
  }

  return (
    <>
      <ContextMenu.Root
        open={open}
        onOpenChange={(next) => {
          if (next) getSelection()?.removeAllRanges()
          setOpen(next)
        }}
      >
        <ContextMenu.Trigger
          {...props}
          onPointerDownCapture={() => {
            selected.current = getSelection()?.isCollapsed === false
          }}
          onContextMenu={(e: MouseEvent) =>
            press(e, e, (e.nativeEvent as PointerEvent).pointerType === "touch")
          }
          onTouchStart={(e: TouchEvent) => press(e, e.touches[0]!, true)}
          onClickCapture={(e) => {
            // Lifting the finger after a long press is no press on what is there.
            if (open) {
              e.preventDefault()
              e.stopPropagation()
            } else onClickCapture?.(e)
          }}
          // A long press would select a word as well.
          className={cn(
            "[&_a]:[-webkit-touch-callout:default] [&_[data-passage]]:bg-primary/15 [@media(hover:none)]:[&_[data-event]]:select-none",
            className,
          )}
        />
        <DropdownMenuContent className="w-auto min-w-40" finalFocus={() => goesTo.current ?? false}>
          {react && (
            <>
              <div className="flex">
                {offered().map((emoji) => {
                  const on = hasEmoji(own, emoji)
                  const label = inColour(emoji)
                  return (
                    <DropdownMenuItem
                      key={emoji}
                      aria-label={(on ? m.reaction_remove : m.reaction_add)({ emoji: label })}
                      className={cn(cell, "font-emoji text-lg leading-none", on && "bg-primary/15")}
                      onClick={() => react(emoji, !on)}
                    >
                      {label}
                    </DropdownMenuItem>
                  )
                })}
                <DropdownMenuItem
                  aria-label={m.react()}
                  className={cn(cell, "text-muted-foreground")}
                  onClick={() => setChoosing(true)}
                >
                  <SmilePlus />
                </DropdownMenuItem>
              </div>
              <DropdownMenuSeparator />
            </>
          )}
          {answer && (
            <DropdownMenuItem onClick={(e) => writes(e, () => answer())}>
              <Reply />
              {m.reply()}
            </DropdownMenuItem>
          )}
          {quote && passage && (
            <DropdownMenuItem onClick={(e) => writes(e, () => quote(passage.innerText))}>
              <TextQuote />
              {m.reply_passage()}
            </DropdownMenuItem>
          )}
          {text && (
            <DropdownMenuItem onClick={() => void copy(text)}>
              <Copy />
              {m.copy()}
            </DropdownMenuItem>
          )}
          {keep && (
            <DropdownMenuItem onClick={() => keep(!kept)}>
              <Bookmark className={cn(kept && "fill-current")} />
              {kept ? m.favorite_drop() : m.favorite_keep()}
            </DropdownMenuItem>
          )}
        </DropdownMenuContent>
      </ContextMenu.Root>
      {choosing && place && react && (
        <ReactPopup
          conversationId={conversationId}
          sides={sides}
          react={react}
          at={place}
          close={() => setChoosing(false)}
        />
      )}
    </>
  )
}

const cell = "grid size-9 place-items-center p-0 pointer-coarse:size-11"

/** Over plain HTTP a browser has no clipboard for a page but this old way, which copies what
 * is selected. */
async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
  } catch {
    const field = document.createElement("textarea")
    field.value = text
    field.className = "fixed opacity-0"
    document.body.append(field)
    field.select()
    document.execCommand("copy")
    field.remove()
  }
}
