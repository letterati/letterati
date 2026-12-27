import { cn } from "cn"
import { EmojiPicker, type EmojiPickerListComponents, defaultEmojiDataResolver } from "frimousse"
import { Search } from "lucide-react"
import { createContext, type KeyboardEvent, type RefObject, use, useState } from "react"

import { hasEmoji, inColour, recentEmoji, sameEmoji } from "@/lib/emoji"
import { locale, touch } from "@/lib/look"
import { m } from "@/paraglide/messages"
import type { Locale } from "@/paraglide/runtime"
import { Button } from "@/ui/button"
import { InputGroup, InputGroupAddon } from "@/ui/input-group"

/** Where the names of the emoji are (emoji-data.ts). */
const names = import.meta.env.EMOJI_DATA as string

const languages: Record<Locale, "en" | "zh"> = { en: "en", "zh-Hans": "zh" }

/** A finger needs larger ones, of which fewer fit. */
const columns = touch ? 7 : 8

/** Those used last are there twice, and every cell with the same emoji is lit up at once:
 * the first has this before it. The other kinds are counted from 0. */
const again = "recent:"
const recentKind = 100
const bareOf = (cell: string) => (cell.startsWith(again) ? cell.slice(again.length) : cell)

/** Those that the user has on the message. */
const Chosen = createContext<string[]>([])

/** Every emoji, to choose one. */
export function Emoji({
  chosen,
  searchRef,
  choose,
}: {
  chosen: string[]
  searchRef: RefObject<HTMLInputElement | null>
  choose(emoji: string): void
}) {
  const [attempt, setAttempt] = useState(0)
  const [failed, setFailed] = useState(false)

  const resolve: typeof defaultEmojiDataResolver = async (language, options) => {
    try {
      const data = await defaultEmojiDataResolver(language, options)
      forgetOlder()
      const recent = recentEmoji()
        .flatMap((emoji) => data.emojis.find((e) => sameEmoji(e.emoji, emoji)) ?? [])
        .map((e) => ({ ...e, emoji: again + e.emoji, category: recentKind }))
      return {
        ...data,
        categories: [{ index: recentKind, label: m.emoji_recent() }, ...data.categories],
        emojis: [...recent, ...data.emojis],
      }
    } catch (error) {
      if (!options?.signal?.aborted) setFailed(true)
      throw error
    }
  }

  if (failed)
    return (
      <div className="grid h-full w-76 max-w-full place-content-center justify-items-center gap-3 p-4">
        <p role="alert" className="ui text-stuck">
          {m.emoji_failed()}
        </p>
        <Button
          variant="outline"
          className="max-md:h-11"
          onClick={() => {
            setFailed(false)
            setAttempt(attempt + 1)
          }}
        >
          {m.first_again()}
        </Button>
      </div>
    )
  return (
    <Chosen value={chosen}>
      <EmojiPicker.Root
        key={attempt}
        locale={languages[locale.get()]}
        emojibaseUrl={names}
        resolveEmojiData={resolve}
        columns={columns}
        onEmojiSelect={({ emoji }) => choose(bareOf(emoji))}
        className="flex h-full w-fit flex-col"
      >
        <InputGroup className="mx-2 mt-2 mb-1 w-auto shrink-0 max-md:h-11">
          <InputGroupAddon>
            <Search />
          </InputGroupAddon>
          <EmojiPicker.Search
            ref={searchRef}
            data-slot="input-group-control"
            placeholder={m.emoji_search()}
            aria-label={m.emoji_search()}
            onKeyDown={onKey}
            className="h-full min-w-0 flex-1 bg-transparent px-2 text-base outline-none placeholder:text-muted-foreground md:text-sm [&::-webkit-search-cancel-button]:appearance-none"
          />
        </InputGroup>
        <EmojiPicker.Viewport className="min-h-0 flex-1 outline-none">
          <EmojiPicker.Empty className="ui absolute inset-0 grid place-items-center text-muted-foreground">
            {m.emoji_none()}
          </EmojiPicker.Empty>
          <EmojiPicker.List className="pb-1.5 select-none" components={parts} />
        </EmojiPicker.Viewport>
        {!touch && (
          <p
            // It is read out already.
            aria-hidden
            className="label flex h-9 w-(--frimousse-viewport-width) shrink-0 items-center border-t px-3 text-muted-foreground"
          >
            <EmojiPicker.ActiveEmoji>
              {({ emoji }) => <span className="truncate">{emoji?.label}</span>}
            </EmojiPicker.ActiveEmoji>
          </p>
        )}
      </EmojiPicker.Root>
    </Chosen>
  )
}

/** They stay the same ones, or all cells would be made anew each time. */
const parts: Partial<EmojiPickerListComponents> = {
  CategoryHeader: ({ category, className, ...rest }) => (
    <div
      {...rest}
      className={cn("label bg-popover px-3 pt-2 pb-1 text-muted-foreground", className)}
    >
      {category.label}
    </div>
  ),
  Row: ({ className, ...rest }) => (
    <div {...rest} className={cn("scroll-my-1 pl-2 pointer-coarse:px-1", className)} />
  ),
  Emoji: function Cell({ emoji: { emoji, label, isActive }, ...rest }) {
    const on = hasEmoji(use(Chosen), bareOf(emoji))
    return (
      <button
        type="button"
        {...rest}
        aria-label={on ? m.reaction_on({ emoji: label }) : label}
        className={cn(
          "grid size-9 place-items-center text-xl leading-none pointer-coarse:size-11 pointer-coarse:text-2xl",
          isActive && "bg-accent",
          on && "bg-primary/15 inset-ring inset-ring-primary/50",
        )}
      >
        {inColour(bareOf(emoji))}
      </button>
    )
  },
}

/** An Enter that waits until what was typed is searched for. */
let held = false

/** Frimousse hears the keys at the document. Those of an input method are not for it, and
 * neither is an Enter right after the last letter, which would choose from what was found
 * before: that comes once the search is done. */
function onKey(event: KeyboardEvent<HTMLInputElement>) {
  if (event.nativeEvent.isComposing) return event.stopPropagation()
  if (event.key !== "Enter" || held) return undefined
  event.preventDefault()
  event.stopPropagation()
  const field = event.currentTarget
  return searched(() => {
    held = true
    field.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }),
    )
    held = false
  })
}

/** Safari has no such time, and Frimousse waits for 10 ms there. */
const idle = (next: () => void) =>
  typeof requestIdleCallback === "function"
    ? requestIdleCallback(next, { timeout: 100 })
    : setTimeout(next, 10)

/** Frimousse takes in what was typed with the next frame, and searches as soon as the page
 * has nothing else to do; the second time that is so, it has. */
function searched(then: () => void) {
  requestAnimationFrame(() => idle(() => idle(then)))
}

/** Frimousse keeps the names in this browser by their address, and those of an earlier
 * version for good: they are as large as all else that is kept here together. */
function forgetOlder() {
  try {
    for (const key of Object.keys(localStorage))
      if (key.startsWith("frimousse/data/") && !key.startsWith(`frimousse/data/${names}/`))
        localStorage.removeItem(key)
  } catch {
    // Storage is off, and nothing was kept.
  }
}
