import { Popover } from "@base-ui/react/popover"
import { Composer as Box, Seal } from "@letterati/react"
import { cn } from "cn"
import { AtSign, X } from "lucide-react"
import {
  type ComponentProps,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react"

import { touch } from "@/lib/look"
import { mention, named, type Person } from "@/lib/mention"
import { setChosen, setWords, useChosen, useWords } from "@/lib/words"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

const nobody: Person[] = []

/** Where one writes to an agent, or to a room. The words stay in this browser
 * until they are sent, whichever page they were begun on. */
export function Composer({
  draft,
  name,
  hue,
  working = false,
  people = nobody,
  shown = false,
  placeholder,
  from,
  fieldRef,
  above,
  tools,
  send,
}: {
  /** The name the words are kept by until they are sent. */
  draft: string
  /** Whom they go to when nobody is named. */
  name: string
  hue?: number
  working?: boolean
  /** Those who can be named, where there are several. */
  people?: Person[]
  /** Whether it says whom they go to when nobody is named, where that is not
   * plain. */
  shown?: boolean
  /** While nobody is named. */
  placeholder: string
  /** The portrait whose light runs down to the box, or those of several. */
  from?: ComponentProps<typeof Box>["from"]
  /** The field itself, for a page that has something else to press first. */
  fieldRef?: RefObject<HTMLTextAreaElement | null>
  /** Stands over the words, in the same frame. */
  above?: ReactNode
  /** Stands at the foot of the box. */
  tools?: ReactNode
  /** Says whether the words are on their way. False means that they are too
   * long, and nothing that they stay where they are. */
  send(text: string, to: string[]): boolean | undefined
}) {
  const own = useRef<HTMLTextAreaElement>(null)
  const field = fieldRef ?? own
  const around = useRef<HTMLDivElement>(null)
  const text = useWords(draft)
  const chosen = useChosen(draft)
  const to = people.filter((p) => chosen.includes(p.id))
  const [long, setLong] = useState(false)
  const several = people.length > 1

  const list = useId()
  const [cursor, setCursor] = useState(0)
  const [marked, setMarked] = useState(0)
  /** The @ that is to stay one. */
  const [left, setLeft] = useState<number>()
  const composing = useRef(false)
  const found = several ? mention(text, cursor, people) : undefined
  const open = found && "found" in found && found.from !== left ? found : undefined
  const at = open ? Math.min(marked, open.found.length - 1) : 0

  useEffect(() => {
    if (!touch) field.current?.focus({ preventScroll: true })
  }, [field])
  /** Where the cursor goes once the words have changed. */
  const next = useRef<number>(undefined)
  useLayoutEffect(() => {
    if (next.current === undefined) return
    field.current?.setSelectionRange(next.current, next.current)
    next.current = undefined
  })

  function put(value: string, place?: number) {
    setWords(draft, value)
    setLong(false)
    if (place === undefined) return
    next.current = place
    setCursor(place)
  }
  /** Names somebody, whose name took the place of the words up to `end`. */
  function take(value: string, start: number, end: number, place: number, who: Person) {
    if (!chosen.includes(who.id)) setChosen(draft, [...to.map((p) => p.id), who.id])
    const now = named(value, start, end, who.name)
    put(now, Math.max(0, now.length - (value.length - place)))
    setMarked(0)
  }
  function wrote(value: string) {
    const place = field.current?.selectionStart ?? value.length
    const behind = several && !composing.current ? mention(value, place, people) : undefined
    if (behind && "person" in behind && behind.from !== left)
      return take(value, behind.from, behind.end, place, behind.person)
    if (!behind) setLeft(undefined)
    setCursor(place)
    setMarked(0)
    put(value)
  }
  const choose = (who: Person) => open && take(text, open.from, cursor, cursor, who)

  function keys(event: KeyboardEvent) {
    if (event.nativeEvent.isComposing) return
    if (event.key === "Backspace" && !text && to.length > 0)
      setChosen(
        draft,
        to.slice(0, -1).map((p) => p.id),
      )
    if (!open) return
    const count = open.found.length
    if (event.key === "ArrowDown") setMarked((at + 1) % count)
    else if (event.key === "ArrowUp") setMarked((at + count - 1) % count)
    else if (event.key === "Escape") setLeft(open.from)
    else if (event.key === "Enter" || event.key === "Tab") choose(open.found[at]!)
    else return
    event.preventDefault()
    event.stopPropagation()
  }
  /** Types the @ for whoever has no key for it at hand. */
  function begin() {
    const { selectionStart: start, selectionEnd: end } = field.current!
    const before = text.slice(0, start)
    const sign = /[\w.]$/.test(before) ? " @" : "@"
    field.current!.focus()
    setLeft(undefined)
    setMarked(0)
    put(before + sign + text.slice(end), start + sign.length)
  }

  return (
    // oxlint-disable-next-line jsx-a11y/no-static-element-interactions -- the keys are those of the field within
    <div
      ref={around}
      // Whom it goes to stands right over the words, below what else is there.
      className="w-full [&_.lt-composer-above]:order-first [&_textarea]:min-h-7!"
      onKeyDownCapture={keys}
      onSelect={() => setCursor(field.current!.selectionStart)}
      onCompositionStart={() => {
        composing.current = true
      }}
      onCompositionEnd={() => {
        composing.current = false
        wrote(field.current!.value)
      }}
    >
      {long && (
        <p role="alert" className="ui pb-2 text-stuck">
          {m.chat_too_long()}
        </p>
      )}
      <Popover.Root
        open={!!open}
        onOpenChange={(opened, { reason }) => {
          if (!opened && reason === "outside-press") setLeft(open?.from)
        }}
      >
        <Popover.Portal>
          <Popover.Positioner
            anchor={around}
            side="top"
            align="start"
            sideOffset={4}
            className="z-50"
          >
            {/* oxlint-disable jsx-a11y/prefer-tag-over-role -- a <select> cannot stand beside a field one writes in */}
            <Popover.Popup
              // The field keeps the focus, and its keys choose.
              initialFocus={false}
              finalFocus={false}
              id={list}
              role="listbox"
              aria-label={m.room_name_whom()}
              className="max-h-60 w-64 overflow-y-auto bg-popover p-1 text-popover-foreground shadow-md outline-none"
            >
              {open?.found.map((who, i) => (
                // oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/interactive-supports-focus -- the field has the keys
                <div
                  key={who.id}
                  id={`${list}-${i}`}
                  role="option"
                  aria-selected={i === at}
                  ref={i === at ? (row) => row?.scrollIntoView({ block: "nearest" }) : undefined}
                  className={cn(
                    "ui flex h-8.5 cursor-default items-center gap-2.5 px-2 pointer-coarse:h-11",
                    i === at && "bg-accent text-accent-foreground",
                  )}
                  onPointerMove={() => setMarked(i)}
                  // On a phone the keyboard stays too.
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => choose(who)}
                >
                  <Seal name={who.name} hue={who.hue} mark={who.mark} size={22} />
                  <span className="truncate">{who.name}</span>
                </div>
              ))}
            </Popover.Popup>
            {/* oxlint-enable jsx-a11y/prefer-tag-over-role */}
          </Popover.Positioner>
        </Popover.Portal>
      </Popover.Root>
      <Box
        fieldRef={field}
        list={open && { id: list, active: `${list}-${at}` }}
        from={from}
        to={to.length > 0 ? to.map((p) => p.name) : name}
        hideTo={!shown && to.length === 0}
        hue={hue}
        working={working}
        value={text}
        onChange={wrote}
        onSend={(words) => {
          const gone = send(
            words,
            to.map((p) => p.id),
          )
          setLong(gone === false)
          if (!gone) return
          setWords(draft, "")
          setChosen(draft, [])
        }}
        enterSends
        above={above}
        placeholder={
          to.length > 0
            ? m.chat_say({ name: to.map((p) => p.name).join(m.list_separator()) })
            : placeholder
        }
        tools={
          several ? (
            <>
              <Button
                variant="ghost"
                size="icon"
                aria-label={m.room_name_somebody()}
                className="max-md:size-11 pointer-coarse:size-11"
                onClick={begin}
              >
                <AtSign />
              </Button>
              {to.length > 0 && to.map((p) => p.name).join() !== name && (
                <Button
                  variant="ghost"
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={() => {
                    setChosen(draft, [])
                    field.current?.focus()
                  }}
                >
                  <X />
                  {m.room_name_nobody({ name })}
                </Button>
              )}
              {tools && <div className="flex min-w-32 flex-1">{tools}</div>}
            </>
          ) : (
            tools
          )
        }
      />
    </div>
  )
}
