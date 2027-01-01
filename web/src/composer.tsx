import { Popover } from "@base-ui/react/popover"
import { Code, ConnectError } from "@connectrpc/connect"
import { Composer as Box, Seal } from "@letterati/react"
import { cn } from "cn"
import { AtSign, File as FileIcon, Users, X } from "lucide-react"
import {
  type ClipboardEvent,
  type ComponentProps,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
  useEffect,
  useEffectEvent,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react"

import { Attach, Attached, useDrop } from "@/attach"
import type { Comers } from "@/joining"
import { compactCommand } from "@/lib/compact-command"
import { asFile, type Kept, pasted } from "@/lib/files"
import { touch } from "@/lib/look"
import { goesOn } from "@/lib/marked-lines"
import { begun, beginning, named, type Person } from "@/lib/mention"
import { portraitOf } from "@/lib/portrait"
import { insert } from "@/lib/speech"
import { add, clear, mostFiles, useUploads } from "@/lib/uploads"
import { addPlaces, clearPlaces, pointed, usePlaces } from "@/lib/places"
import { setReply, useReply } from "@/lib/reply"
import type { About } from "@/lib/talk"
import { type Back, setCameBack, setWords, useCameBack, useWords } from "@/lib/words"
import { m } from "@/paraglide/messages"
import { Path } from "@/quoted"
import { Recipient } from "@/recipient"
import { Replied, saidBy } from "@/replied"
import { Microphone, Recorded, useSpeaking } from "@/speak"
import { Button } from "@/ui/button"

const nobody: Person[] = []
const unknown = (id: string): Person => ({ id, name: "" })
const unnamed = { to: nobody, joins: nobody, all: false, bare: false }

/** What was just tried cannot be: the words are too long, there are too many
 * files, or not all of them are there; or the core did not do it. Or nobody is there to
 * hear them, those they name cannot all come in, or it is a whisper and they name more
 * than one. Or it is a command that takes nothing with it, or finds nothing to do. */
type Hitch =
  | "long"
  | "many"
  | "wait"
  | "failed"
  | "lost"
  | "nobody"
  | "alone"
  | "apart"
  | "one"
  | "extra"
  | "carries"
  | "nothing"

/** How many are offered after an @. */
const most = 20

/** The files that are offered for what was typed after an @. Until there is an answer, those
 * found before stay as far as they still have it. */
function useFiles(find: Finding | undefined, typed: string | undefined) {
  const [now, setNow] = useState<{ typed: string; files: string[] }>()
  const ask = useEffectEvent((words: string, signal: AbortSignal) => find?.(words, signal))
  // Where an @ and a word without a space are not, nobody looks for a file.
  const words = find && typed && !/\s/.test(typed) ? typed : undefined
  useEffect(() => {
    if (words === undefined) return
    const stop = new AbortController()
    const later = setTimeout(async () => {
      const files = (await ask(words, stop.signal)) ?? []
      if (!stop.signal.aborted) setNow({ typed: words, files })
    }, 120)
    return () => {
      clearTimeout(later)
      stop.abort()
    }
  }, [words])
  if (words === undefined || !now) return []
  if (now.typed === words) return now.files
  return now.files.filter((path) => path.toLowerCase().includes(words.toLowerCase()))
}

type Finding = (words: string, signal: AbortSignal) => Promise<string[]>

/** Where one writes to an agent, or to a room. The words and the files that go
 * along stay in this browser until they are sent, whichever page they were
 * begun on. */
export function Composer({
  draft,
  near,
  name,
  hue,
  working = false,
  people = nobody,
  comers,
  called = unknown,
  recipient,
  speakTo,
  nudge,
  compact,
  whispers = false,
  encloses = false,
  find,
  tall = false,
  placeholder,
  from,
  fieldRef,
  above,
  tools,
  send,
}: {
  /** The name the words are kept by until they are sent. */
  draft: string
  /** The conversation it is, or the agents one is about to begin with, by their
   * ids: what they are called is spelled right when somebody says it. */
  near: string[]
  /** Whom they go to when nobody is named. */
  name: string
  /** The colour of whoever is at work. While nobody is, it is that of the one they
   * go to. */
  hue?: number
  working?: boolean
  /** Those who are there. */
  people?: Person[]
  /** Those who are not, and come with the words that name them. Only a room has any. */
  comers?: Comers
  /** Everybody who has ever spoken there, by their ids: one can reply to them all. */
  called?(id: string): Person
  /** The one of them the words go to when nobody is named. */
  recipient?: string
  /** Has them go to another one from now on. */
  speakTo?(id: string): Promise<unknown>
  /** Has one look at what it has not seen, which a name without words does. Left
   * out where that cannot be. */
  nudge?(id: string): Promise<unknown>
  /** What `/compact` does: it has the coding agent there make its conversation shorter
   * for its model, and is said to nobody. Left out where none is. */
  compact?: { name: string; open: boolean; begin(): Promise<unknown> }
  /** Whether nobody but one agent sees what is written. */
  whispers?: boolean
  /** Whether many words that are pasted go along as a file. That is only for a coding agent,
   * which has the file on its machine: an agent without a Space could not read it. */
  encloses?: boolean
  /** Finds files where the room works, by a part of their paths. Left out where it has no
   * such place. */
  find?: Finding
  /** Whether there is room for some lines from the start. */
  tall?: boolean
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
   * long, and nothing that they stay where they are. Whom they are for is told
   * where there are several, and it may be all of them. */
  send(text: string, to: string[], files: Kept[], toAll: boolean, about: About): boolean | undefined
}) {
  const own = useRef<HTMLTextAreaElement>(null)
  const field = fieldRef ?? own
  const around = useRef<HTMLDivElement>(null)
  const text = useWords(draft)
  const several = people.length > 1
  const known = comers ? [...people, ...comers.who] : people
  const places = usePlaces(draft)
  const mentioned = named(text, known, pointed(text, places))
  // With one alone there is nobody to tell apart, and an @ is only a sign.
  const { to, all, bare, joins } = several || mentioned.joins.length > 0 ? mentioned : unnamed
  const speaksTo = people.find((p) => p.id === recipient)
  const back = useCameBack(draft)
  const uploads = useUploads(draft)
  const reply = useReply(draft)
  // A reply is for whoever said what it answers, as if it named them.
  const answered = several ? people.find((p) => p.id === reply?.who) : undefined
  const whom = [...to, ...(answered && !to.includes(answered) ? [answered] : []), ...joins]
  const names = all || whom.length > 0
  const command = compact && compactCommand(text)
  const [tried, setTried] = useState<Hitch>()
  const waits = uploads.some((u) => !u.kept && !u.failed)
  const failed = uploads.some((u) => u.failed)
  // It is said until it is so no more.
  const over = (tried === "wait" && !waits) || (tried === "failed" && !failed)
  const hitch = over ? undefined : tried
  const nameable = [
    ...(several || joins.length > 0 ? people : nobody),
    ...(several && !whispers ? [{ id: "all", name: m.room_everyone(), mark: <Users /> }] : nobody),
    // Whoever could not come together with those who are named is not offered.
    ...(comers?.who.filter((p) => joins.includes(p) || comers.together([...joins, p])) ?? nobody),
  ]
  // Who is only nudged, since nothing is said to them.
  const only = !whispers && bare && joins.length === 0 && uploads.length === 0 && !reply
  const nudged = (all ? people : to).filter((p) => !p.away)

  const list = useId()
  const [cursor, setCursor] = useState(0)
  const [marked, setMarked] = useState(0)
  /** The @ that is to stay one. */
  const [left, setLeft] = useState<number>()
  const composing = useRef(false)
  const typed = nameable.length > 0 || find ? begun(text, cursor) : undefined
  const typing = typed && typed.from !== left ? typed : undefined
  const there = useFiles(find, typing?.typed)
  const offered = typing && [
    ...beginning(typing.typed, nameable).map((who) => ({ key: who.id, who, path: undefined })),
    ...there.map((path) => ({ key: `/${path}`, who: undefined, path })),
  ]
  const open = offered?.length ? { from: typing!.from, found: offered.slice(0, most) } : undefined
  const at = open ? Math.min(marked, open.found.length - 1) : 0

  useEffect(() => {
    if (touch || !field.current) return
    // Behind what is there already: a room that a coding agent comes into has
    // another box from then on, while somebody may be writing.
    field.current.setSelectionRange(field.current.value.length, field.current.value.length)
    field.current.focus({ preventScroll: true })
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
    setTried(undefined)
    setCameBack(draft, undefined)
    if (place === undefined) return
    next.current = place
    setCursor(place)
  }
  /** Writes out the name of somebody after the @, or where a file is. */
  function choose({ who, path }: { who?: Person; path?: string }) {
    if (!open) return
    const behind = text.slice(cursor)
    const words = who ? who.name : path!
    const before = `${text.slice(0, open.from)}@${words}${/^\s/.test(behind) ? "" : " "}`
    if (path) addPlaces(draft, [{ path, line: 0, removed: false }])
    put(before + behind, before.length)
    setMarked(0)
  }
  function wrote(value: string) {
    const place = field.current?.selectionStart ?? value.length
    if (begun(value, place)?.from !== left) setLeft(undefined)
    setCursor(place)
    setMarked(0)
    put(value)
  }
  function attach(files: File[], folders?: File[]) {
    if (files.length + (folders?.length ?? 0) === 0) return
    setTried(add(draft, uploads.length, files, folders) ? undefined : "many")
    if (!touch) field.current?.focus({ preventScroll: true })
  }
  /** Whether what is being pasted is to stay words, which Shift asks for. */
  const asWords = useRef(false)
  /** Takes what is pasted for files, unless it is words that belong where one writes. */
  function paste(event: ClipboardEvent) {
    const files = pasted(event.clipboardData)
    // Where no more files can go along, words are not to be lost.
    if (files.length === 0 && encloses && !asWords.current && uploads.length < mostFiles) {
      const taken = uploads.map((u) => u.name)
      const file = asFile(event.clipboardData.getData("text/plain"), taken)
      if (file) files.push(file)
    }
    if (files.length === 0) return
    event.preventDefault()
    attach(files)
  }
  const dropping = useDrop(attach)
  /** Until somebody was in the field, the cursor is behind the words. */
  const entered = useRef(false)
  /** What was spoken, while a word is being composed that it must not break. */
  const spoken = useRef("")
  function say(words: string) {
    if (composing.current) {
      spoken.current = words
      return
    }
    const { value, selectionEnd } = field.current!
    const now = insert(value, entered.current ? selectionEnd : value.length, words)
    put(now.text, now.place)
    refocus()
  }
  // On a phone that would bring up the keyboard.
  const refocus = () => !touch && field.current?.focus({ preventScroll: true })
  const speaking = useSpeaking(draft, near, say)
  function pick(who: Person) {
    if (who.id === recipient) return
    setTried(undefined)
    speakTo?.(who.id).catch(() => setTried("lost"))
  }
  /** Sends what is written, or nudges those it would be for if that is nothing. */
  function go(words: string) {
    // It is never said to anybody, whatever is wrong with it.
    if (compact && compactCommand(words)) return shorten(words)
    if (failed || waits) return setTried(failed ? "failed" : "wait")
    if (whispers && (all || whom.length > 1)) return setTried("one")
    if (comers && people.length === 0 && joins.length === 0) return setTried("alone")
    if (comers && !comers.together(joins)) return setTried("apart")
    const joining = joins.length > 0 ? comers!.take(joins) : undefined
    // What keeps them from coming stands beside their names.
    if (joins.length > 0 && !joining) return setTried(undefined)
    if (!only) {
      const those = names || !several ? whom : [speaksTo ?? []].flat()
      const files = uploads.flatMap((u) => u.kept ?? [])
      const said = words.trim()
      const paths = pointed(said, places)
      const marks = [...(names ? named(said, known, paths).marks : []), ...paths]
      const coming = joining?.coding
      if (coming) {
        // It has an id of its own only from now on.
        const program = joins.find((p) => !joining.agents.includes(p.id))
        for (const one of marks) if (one.who === program?.id) one.who = coming.id
      }
      const gone = send(
        words,
        those.filter((p) => !p.joins).map((p) => p.id),
        files,
        all,
        { marks, reply, joining },
      )
      setTried(gone === false ? "long" : undefined)
      if (!gone) return
    } else {
      if (!nudge || nudged.length === 0) return setTried("nobody")
      setTried(undefined)
      Promise.all(nudged.map((p) => nudge(p.id))).catch(() => setTried("lost"))
    }
    setWords(draft, "")
    clearPlaces(draft)
    setReply(draft)
    setCameBack(draft, undefined)
    clear(draft)
  }

  /** Whether the core was told of the command and has not answered: pressed twice, it
   * counts once. */
  const asking = useRef(false)
  function shorten(words: string) {
    if (compactCommand(words) === "extra") return setTried("extra")
    if (uploads.length > 0 || reply) return setTried("carries")
    if (asking.current) return
    asking.current = true
    setTried(undefined)
    compact!
      .begin()
      .then(
        // What was written meanwhile stays.
        () => (field.current?.value ?? words) === words && setWords(draft, ""),
        (error) =>
          setTried(ConnectError.from(error).code === Code.FailedPrecondition ? "nothing" : "lost"),
      )
      .finally(() => (asking.current = false))
  }

  function keys(event: KeyboardEvent) {
    asWords.current = event.shiftKey && event.key.toLowerCase() === "v"
    if (event.nativeEvent.isComposing) return
    if (!open) {
      if (event.key === "Escape" && reply) setReply(draft)
      if (event.key === "Enter" && event.shiftKey && !event.ctrlKey && !event.metaKey)
        another(event)
      return
    }
    const count = open.found.length
    if (event.key === "ArrowDown") setMarked((at + 1) % count)
    else if (event.key === "ArrowUp") setMarked((at + count - 1) % count)
    else if (event.key === "Escape") setLeft(open.from)
    else if (event.key === "Enter" || event.key === "Tab") choose(open.found[at]!)
    else return
    event.preventDefault()
    event.stopPropagation()
  }
  /** Begins another line of a quote or a list with its sign, or ends it. It is typed as the
   * browser does, so that it can be taken back. */
  function another(event: KeyboardEvent) {
    const { value, selectionStart, selectionEnd } = field.current!
    const line = goesOn(value, selectionStart, selectionEnd)
    if (!line) return
    event.preventDefault()
    field.current!.setSelectionRange(line.from, line.to)
    if (!document.execCommand(line.put ? "insertText" : "delete", false, line.put))
      put(value.slice(0, line.from) + line.put + value.slice(line.to), line.from + line.put.length)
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
      className={cn("relative w-full", tall ? "[&_textarea]:min-h-19.5!" : "[&_textarea]:min-h-7!")}
      onKeyDownCapture={keys}
      onKeyUpCapture={() => {
        asWords.current = false
      }}
      onPaste={paste}
      onFocus={() => {
        if (document.activeElement === field.current) entered.current = true
      }}
      onSelect={() => setCursor(field.current!.selectionStart)}
      onCompositionStart={() => {
        composing.current = true
      }}
      onCompositionEnd={() => {
        composing.current = false
        wrote(field.current!.value)
        if (spoken.current) say(spoken.current)
        spoken.current = ""
      }}
    >
      {(hitch || back) && (
        <p role="alert" className={cn("ui pb-2", hitch !== "wait" && "text-stuck")}>
          {hitch ? hitches[hitch]() : cameBack[back!]()}
        </p>
      )}
      {dropping && (
        <p className="ui pointer-events-none absolute inset-0 z-10 grid place-items-center rounded-(--lt-radius-light) border-2 border-dashed border-ring bg-card">
          {m.files_drop()}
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
              aria-label={find ? m.name_or_file_which() : m.room_name_whom()}
              className={cn(
                "max-h-60 max-w-(--available-width) overflow-y-auto bg-popover p-1 text-popover-foreground shadow-md outline-none",
                find ? "w-96" : "w-64", // a path is longer than a name
              )}
            >
              {open?.found.map(({ key, who, path }, i) => (
                // oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/interactive-supports-focus -- the field has the keys
                <div
                  key={key}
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
                  onClick={() => choose({ who, path })}
                >
                  {who ? (
                    <>
                      <Seal {...portraitOf(who)} size={22} />
                      <span className="truncate">{who.name}</span>
                      {who.joins && (
                        <span className="label ml-auto shrink-0 text-muted-foreground">
                          {m.room_joining()}
                        </span>
                      )}
                    </>
                  ) : (
                    <>
                      <FileIcon aria-hidden className="mx-0.75 size-4 shrink-0 opacity-70" />
                      <Path className="code">{path!}</Path>
                    </>
                  )}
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
        to={all ? m.room_everyone() : names ? whom.map((p) => p.name) : name}
        hideTo
        hue={
          hue ??
          (all || whom.length > 1
            ? undefined
            : (whom[0] ?? speaksTo ?? (several ? undefined : people[0]))?.hue)
        }
        working={working}
        value={text}
        onChange={wrote}
        ready={uploads.length > 0}
        onSend={go}
        enterSends
        above={
          command === "compact" ||
          (several && !names) ||
          joins.length > 0 ||
          uploads.length > 0 ||
          speaking.now ||
          reply ? (
            <>
              {above}
              {command === "compact" && (
                <p className="remark pb-1 text-muted-foreground">
                  {(compact!.open ? m.compact_already : m.compact_command)({ name: compact!.name })}
                </p>
              )}
              {comers?.row}
              {reply && (
                <Subject name={m.reply_remove()} remove={() => setReply(draft)} back={refocus}>
                  <Replied of={reply} by={saidBy(reply, called)} agent={name} className="flex-1" />
                </Subject>
              )}
              {uploads.length > 0 && <Attached draft={draft} uploads={uploads} />}
              <Recorded of={speaking} back={refocus} />
              {speaksTo && !names && several && !command && (
                <Recipient people={people} now={speaksTo} field={field} pick={pick} />
              )}
            </>
          ) : (
            above
          )
        }
        placeholder={
          answered
            ? (whispers ? m.contact_whisper : m.chat_say)({ name: answered.name })
            : placeholder
        }
        tools={
          <>
            <Attach chosen={attach} />
            <Microphone of={speaking} />
            {(nameable.length > 0 || find) && (
              <Button
                variant="ghost"
                size="icon"
                aria-label={find ? m.name_or_file() : m.room_name_somebody()}
                className="max-md:size-11 pointer-coarse:size-11"
                onClick={begin}
              >
                <AtSign />
              </Button>
            )}
            {tools}
          </>
        }
      />
    </div>
  )
}

/** What the words are about, with a button that takes it away. */
const Subject = ({
  name,
  remove,
  back,
  children,
}: {
  name: string
  remove(): void
  back(): void
  children: ReactNode
}) => (
  <div className="flex min-w-0 items-center gap-1">
    {children}
    <Button
      variant="ghost"
      size="icon-sm"
      aria-label={name}
      className="text-muted-foreground max-md:size-11 pointer-coarse:size-11"
      onClick={() => {
        remove()
        back()
      }}
    >
      <X />
    </Button>
  </div>
)

const cameBack: Record<Back, () => string> = {
  left: m.room_came_back,
  joining: m.room_not_joined,
  directory: m.room_no_directory,
}

const hitches: Record<Hitch, () => string> = {
  long: m.chat_too_long,
  many: () => m.files_many({ count: mostFiles }),
  wait: m.files_wait,
  failed: m.files_failed,
  lost: m.models_failed,
  nobody: m.room_nobody_to_nudge,
  alone: m.room_alone,
  apart: m.room_apart,
  one: m.group_whisper_one,
  extra: m.compact_extra,
  carries: m.compact_carries,
  nothing: m.compact_nothing,
}
