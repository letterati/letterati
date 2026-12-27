import { cn } from "cn"
import { useQueryClient } from "@tanstack/react-query"
import {
  type EmojiData,
  EmojiPicker,
  type EmojiPickerListComponents,
  defaultEmojiDataResolver,
} from "frimousse"
import { Search } from "lucide-react"
import { createContext, type KeyboardEvent, type RefObject, use, useMemo, useState } from "react"

import { hasEmoji, inColour, recentEmoji, sameEmoji } from "@/lib/emoji"
import { emojiFor } from "@/lib/library"
import { locale, touch } from "@/lib/look"
import { customTag, type Stuck } from "@/lib/stickers"
import { m } from "@/paraglide/messages"
import type { Locale } from "@/paraglide/runtime"
import { Inline } from "@/sticker"
import type { CollectedSticker } from "@rpc/letterati/v1/stickers_pb"
import { Button } from "@/ui/button"
import { InputGroup, InputGroupAddon } from "@/ui/input-group"

/** Where the names of the emoji are (emoji-data.ts). */
const names = import.meta.env.EMOJI_DATA as string

const languages: Record<Locale, "en" | "zh"> = { en: "en", "zh-Hans": "zh" }

/** A finger needs larger ones, of which fewer fit. */
const columns = touch ? 7 : 8

/** Those used last are there twice, and every cell with the same emoji is lit up at once:
 * the first has this before it. The other kinds are counted from 0. */
const twice = "recent:"
const recentKind = 100
const customKind = 101
/** Two rows of those used last are shown, however wide a row is. */
const mostRecent = 16
const bareOf = (cell: string) => (cell.startsWith(twice) ? cell.slice(twice.length) : cell)

/** What a cell has to know besides its emoji: those that the user has on the message, and
 * the pictures of the custom ones. */
const Around = createContext<{ chosen: string[]; pictures: ReadonlyMap<string, Stuck> }>({
  chosen: [],
  pictures: new Map(),
})

/** Frimousse tells the cells of a row apart by what they are called, and an agent calls its
 * own as it likes. These have no width. */
const apart = "\u200b"

/** The custom emoji of the agents, each once, though several may have it. */
const customOf = (all: CollectedSticker[]) =>
  [...new Map(all.map((one) => [one.file?.sticker?.emojiId, one])).entries()].flatMap(
    ([id, { name, note, file }], i) =>
      id && file
        ? {
            emoji: customTag(id),
            label: name + apart.repeat(i + 1),
            tags: [note, file.sticker!.emoji].filter(Boolean),
            category: customKind,
            version: 0,
            file,
          }
        : [],
  )

/** Every emoji, to choose one, and before them the custom ones of the agents that are in the
 * conversation. */
export function Emoji({
  conversationId,
  chosen,
  searchRef,
  choose,
}: {
  conversationId: string
  chosen: string[]
  searchRef: RefObject<HTMLInputElement | null>
  /** A custom one comes with its picture. */
  choose(emoji: string, picture?: Stuck): void
}) {
  const [attempt, setAttempt] = useState(0)
  const [failed, setFailed] = useState(false)
  /** The custom ones could not be read. The others are there all the same. */
  const [lacks, setLacks] = useState(false)
  const [pictures, setPictures] = useState<ReadonlyMap<string, Stuck>>(new Map())
  const queries = useQueryClient()
  const around = useMemo(() => ({ chosen, pictures }), [chosen, pictures])
  function again() {
    setFailed(false)
    setLacks(false)
    setAttempt(attempt + 1)
  }

  const resolve: typeof defaultEmojiDataResolver = async (language, options) => {
    try {
      const [data, library] = await Promise.all([
        defaultEmojiDataResolver(language, options),
        queries.fetchQuery(emojiFor(conversationId)).catch(() => {}),
      ])
      options?.signal?.throwIfAborted()
      forgetOlder()
      if (!library) setLacks(true)
      const custom = customOf(library?.emoji ?? [])
      setPictures(new Map(custom.map(({ emoji, file }) => [emoji, file])))
      const all: EmojiData["emojis"] = [
        ...custom.map(({ emoji, label, tags, category, version }) => ({
          emoji,
          label,
          tags,
          category,
          version,
        })),
        ...data.emojis,
      ]
      const recent = recentEmoji()
        .flatMap((emoji) => all.find((e) => sameEmoji(e.emoji, emoji)) ?? [])
        .slice(0, mostRecent)
        .map((e) => ({ ...e, emoji: twice + e.emoji, category: recentKind }))
      return {
        ...data,
        categories: [
          { index: recentKind, label: m.emoji_recent() },
          { index: customKind, label: m.custom_emoji() },
          ...data.categories,
        ],
        emojis: [...recent, ...all],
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
        <Button variant="outline" className="max-md:h-11" onClick={again}>
          {m.first_again()}
        </Button>
      </div>
    )
  return (
    <Around value={around}>
      <EmojiPicker.Root
        key={attempt}
        locale={languages[locale.get()]}
        emojibaseUrl={names}
        resolveEmojiData={resolve}
        columns={columns}
        onEmojiSelect={({ emoji }) => choose(bareOf(emoji), pictures.get(bareOf(emoji)))}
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
        {lacks && (
          <p
            role="alert"
            className="label flex w-(--frimousse-viewport-width) shrink-0 items-center justify-between gap-2 px-3 text-stuck"
          >
            {m.custom_emoji_failed()}
            <Button variant="outline" size="xs" className="pointer-coarse:h-11" onClick={again}>
              {m.first_again()}
            </Button>
          </p>
        )}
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
    </Around>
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
    const { chosen, pictures } = use(Around)
    const one = bareOf(emoji)
    const on = hasEmoji(chosen, one)
    const file = pictures.get(one)
    const called = label.replaceAll(apart, "")
    return (
      <button
        type="button"
        {...rest}
        aria-label={on ? m.reaction_on({ emoji: called }) : called}
        className={cn(
          "grid size-9 place-items-center text-xl leading-none pointer-coarse:size-11 pointer-coarse:text-2xl",
          isActive && "bg-accent",
          on && "bg-primary/15 inset-ring inset-ring-primary/50",
        )}
      >
        {file ? (
          // Many that move at once are too much, for the eye and for the browser.
          <Inline of={{ file, text: file.sticker?.emoji ?? "" }} still />
        ) : (
          inColour(one)
        )}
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
