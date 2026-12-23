import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Code, ConnectError } from "@connectrpc/connect"
import { Light, Logo, Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { Settings, UserRound } from "lucide-react"
import {
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
  type SubmitEvent,
  useEffect,
  useRef,
  useState,
} from "react"

import type { Agent, Letter } from "@rpc/letterati/v1/agents_pb"

import { FirstModel, useReady } from "@/first-model"
import { useAgents, useEvents, write } from "@/lib/agents"
import { type Draft, dropDraft, isBlank, isUntouched, pen, useDraft } from "@/lib/draft"
import { locale } from "@/lib/look"
import { explain, type Reason } from "@/lib/models"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import { Button, buttonVariants } from "@/ui/button"

/** With a finger, taking the focus brings up the keyboard over the page. */
const touch = matchMedia("(hover: none)").matches
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone

/** An agent is woken by a letter, whose form already asks for all that is
 * needed: whom it is to, who signs, where and when. The page stays the same
 * one until the agent has spoken, so that its light can run on. */
export function FirstLetter() {
  const agents = useAgents()
  const agent = agents?.[0]
  const events = useEvents(agent?.mainConversationId)
  const draft = useDraft()
  const first = events?.find((e) => e.body.case === "letter")
  const sent = first?.body.case === "letter" ? first.body.value : undefined
  // The one just sent is still at hand until the core shows it, and the page
  // need not go blank in between.
  const letter: Sheet | undefined =
    sent ?? (isBlank(draft) ? undefined : { ...draft, to: draft.name })
  const returned = !!agent?.problem && !agent.awake
  const lost = returned && isUntouched(draft)

  useEffect(() => {
    if (agent?.awake) dropDraft()
  }, [agent?.awake])
  // This browser may not be the one it was written in.
  useEffect(() => {
    if (!lost || !sent) return
    const { to: name, text, sign, place } = sent
    pen({ name, text, sign, place, about: agent.about })
  }, [lost, sent, agent?.about])

  // Until the core has answered, nobody knows which page this is.
  if (!agents || lost) return null
  if (!agent || returned)
    return (
      <Page
        name={draft.name.trim()}
        state="writing"
        status={
          returned ? <span className="text-stuck">{m.first_failed()}</span> : m.first_asleep()
        }
      >
        {() => <Writing trouble={returned ? explain(agent.problem!) : undefined} />}
      </Page>
    )
  if (!letter) return null

  const said = (events ?? []).flatMap((e) =>
    e.body.case === "message" && e.agentId === agent.id
      ? [{ id: String(e.id), text: e.body.value.text }]
      : [],
  )
  const since = agent.workingSince ?? first?.at
  if (said.length === 0 && (!agent.awake || agent.workingSince))
    return (
      <Page
        name={agent.name}
        state="reading"
        status={
          <>
            {letter.text ? m.first_reading() : m.first_woken()}
            {since && <Slow from={timestampMs(since)} />}
          </>
        }
      >
        {({ box }) =>
          letter.text && (
            <div ref={box} className={cn(sheet, "mt-7 w-full max-w-150")}>
              <Written
                letter={letter}
                at={first?.at && timestampMs(first.at)}
                zone={first?.timeZone}
              />
            </div>
          )
        }
      </Page>
    )
  const trouble = agent.problem && !agent.workingSince ? explain(agent.problem) : undefined
  return (
    <Page name={agent.name} hue={agent.hue} state="met" status={met(agent, said.length > 0)}>
      {({ words }) =>
        (said.length > 0 || trouble) && (
          <div
            ref={words}
            className="mt-9 grid max-w-[min(34em,100%)] justify-items-center gap-8 text-center text-[20px] max-md:mt-7 max-md:text-[18px]"
          >
            {said.length > 0 && (
              <div className="message grid gap-4 text-[1em]! leading-[1.7]! text-balance break-words whitespace-pre-line">
                {said.map(({ id, text }) => (
                  <p key={id}>{text}</p>
                ))}
              </div>
            )}
            {trouble && (
              <div className="grid gap-3">
                <Why reason={trouble} />
                <p className="label text-muted-foreground">{m.first_tries_again()}</p>
              </div>
            )}
          </div>
        )
      }
    </Page>
  )
}

function met(agent: Agent, spoke: boolean) {
  if (!spoke && !agent.problem) return m.first_silent()
  return agent.hue === undefined ? m.first_woken() : m.first_colour()
}

/** The letter while it is written, and when it came back unread. */
function Writing({ trouble }: { trouble?: Reason }) {
  const draft = useDraft()
  const ready = useReady()
  const [held, setHeld] = useState(false)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [nameless, setNameless] = useState(false)
  const top = useRef<HTMLInputElement>(null)
  const name = draft.name.trim()

  async function send() {
    if (busy) return
    if (!name) {
      setNameless(true)
      top.current?.focus()
      return
    }
    if (!ready) return setHeld(true)
    setHeld(false)
    setBusy(true)
    setFailed(undefined)
    try {
      await write({
        letter: { to: name, text: draft.text, sign: draft.sign, place: draft.place },
        about: draft.about,
        language: locale.get(),
        timeZone: zone,
      })
    } catch (error) {
      const { code } = ConnectError.from(error)
      // Sent from another page, it is on its way, and this one will show it.
      if (code !== Code.FailedPrecondition)
        setFailed(code === Code.InvalidArgument ? m.first_too_long() : m.models_failed())
    }
    setBusy(false)
  }

  // The letter lay ready, so it goes as soon as there is a model.
  const now = useRef(send)
  useEffect(() => {
    now.current = send
  })
  useEffect(() => {
    if (held && ready) void now.current()
  }, [held, ready])

  return (
    <div className="mt-7 w-full max-w-150">
      <Write
        draft={draft}
        top={top}
        nameless={nameless && !name}
        busy={busy}
        send={() => void send()}
      />
      {failed && <Why reason={{ text: failed }} />}
      <FirstModel held={held} trouble={trouble} again={() => void send()} busy={busy} />
    </div>
  )
}

type Place = RefObject<HTMLDivElement | null>

/** The portrait with its light, which stays while the rest changes. Before
 * the agent wakes nobody is there, so the light is only engraved. Then it
 * falls on the letter, and the portrait moves to the middle. */
function Page({
  name,
  hue,
  state,
  status,
  children,
}: {
  name: string
  hue?: number
  state: "writing" | "reading" | "met"
  status: ReactNode
  children(at: { box: Place; words: Place }): ReactNode
}) {
  const portrait = useRef<HTMLSpanElement>(null)
  const title = useRef<HTMLDivElement>(null)
  const words = useRef<HTMLDivElement>(null)
  const box = useRef<HTMLDivElement>(null)
  const scroller = useRef<HTMLDivElement>(null)
  const writing = state === "writing"

  // A long letter is sent from its end, and the portrait is above it.
  useEffect(() => {
    if (!writing) scroller.current?.scrollTo(0, 0)
  }, [writing])

  return (
    <div ref={scroller} className="h-full overflow-y-auto">
      <div className="relative isolate min-h-full">
        {/* It scrolls away with the portrait. However long the letter is, it
            is no larger than the screen. */}
        <div className="pointer-events-none absolute inset-x-0 top-0 -z-10 h-dvh">
          <Light
            source={portrait}
            clear={[title, words]}
            into={box}
            name={name}
            hue={hue}
            asleep={writing}
            working={state === "reading"}
          />
        </div>
        {writing && (
          <div className="absolute top-6 left-7 max-md:top-4.5 max-md:left-4">
            <Logo kind="lockup" height={24} dot={false} />
          </div>
        )}
        <Link
          to="/settings"
          className={cn(
            buttonVariants({ variant: "ghost" }),
            "absolute top-5 right-5 z-10 text-muted-foreground max-md:top-2 max-md:right-2 max-md:h-11",
          )}
        >
          <Settings />
          {m.nav_settings()}
        </Link>
        <div
          className={cn(
            "grid grid-cols-[minmax(0,1fr)] justify-items-center px-6 pb-14 transition-[padding] duration-1100 ease-[cubic-bezier(.3,0,.15,1)] motion-reduce:transition-none max-md:px-3.5",
            writing ? "pt-[clamp(56px,10.5vh,150px)] max-md:pt-16" : "pt-[24vh] max-md:pt-[20vh]",
          )}
        >
          <div className="grid h-25 place-items-center">
            {name ? (
              <Seal
                name={name}
                size={100}
                hue={hue}
                filled={!writing}
                portraitRef={portrait}
                className="duration-1000"
              />
            ) : (
              <span className="size-25 rounded-full border border-dashed border-input" />
            )}
          </div>
          <div ref={title} className="mt-3 grid max-w-150 justify-items-center text-center">
            {!writing && <h1 className="heading-2">{name}</h1>}
            <output className="ui text-muted-foreground">{status}</output>
          </div>
          {children({ box, words })}
        </div>
      </div>
    </div>
  )
}

const sheet = "border bg-card px-11 pt-9 pb-8 max-md:px-5 max-md:pt-6 max-md:pb-6"
const bare = "bg-transparent outline-none placeholder:text-muted-foreground/75"

/** A dateline in the language of the page. */
const date = (at: number, timeZone: string) => {
  const options = { year: "numeric", month: "long", day: "numeric" } as const
  try {
    return new Date(at).toLocaleDateString(locale.get(), { ...options, timeZone })
  } catch {
    // The core may know zones this browser does not.
    return new Date(at).toLocaleDateString(locale.get(), options)
  }
}

type Sheet = Pick<Letter, "to" | "text" | "sign" | "place">

/** The letter as it was sent. */
function Written({ letter, at, zone: where }: { letter: Sheet; at?: number; zone?: string }) {
  const day = at && date(at, where || zone)
  return (
    <>
      <p className="heading-2 flex items-baseline gap-2.5">
        <span>{m.first_to()}</span>
        <span className="min-w-0 break-words">{letter.to}</span>
      </p>
      <p className="letter mt-4 break-words whitespace-pre-line">{letter.text}</p>
      <div className="mt-7 text-right">
        {letter.sign && <p className="letter">{letter.sign}</p>}
        <p className="note text-muted-foreground">
          {letter.place && day
            ? m.first_dateline({ place: letter.place, date: day })
            : letter.place || day}
        </p>
      </div>
    </>
  )
}

function Write({
  draft,
  top,
  nameless,
  busy,
  send,
}: {
  draft: Draft
  top: RefObject<HTMLInputElement | null>
  nameless: boolean
  busy: boolean
  send(): void
}) {
  const body = useRef<HTMLTextAreaElement>(null)
  const about = useRef<HTMLTextAreaElement>(null)
  const [who, setWho] = useState(!!draft.about)
  const [today] = useState(() => Date.now())
  const name = draft.name.trim()

  useEffect(() => {
    if (!touch) top.current?.focus({ preventScroll: true })
  }, [top])
  useEffect(() => {
    if (who && !about.current?.value) about.current?.focus()
  }, [who])

  function submit(event: SubmitEvent) {
    event.preventDefault()
    send()
  }
  function keys(event: KeyboardEvent) {
    if (event.key !== "Enter" || !(event.metaKey || event.ctrlKey)) return
    event.preventDefault()
    send()
  }

  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- a shortcut for the button below
    <form onSubmit={submit} onKeyDown={keys}>
      <div className={sheet}>
        <label className="heading-2 flex items-baseline gap-2.5">
          <span>{m.first_to()}</span>
          <input
            ref={top}
            value={draft.name}
            maxLength={40}
            aria-label={m.first_name()}
            aria-invalid={nameless || undefined}
            aria-describedby={nameless ? "nameless" : undefined}
            autoComplete="off"
            placeholder={m.first_name_hint()}
            className={cn("min-w-0 flex-1 aria-invalid:placeholder:text-stuck", bare)}
            onChange={(e) => pen({ name: e.target.value })}
            onKeyDown={(e) => {
              if (e.key !== "Enter" || e.nativeEvent.isComposing || e.metaKey || e.ctrlKey) return
              e.preventDefault()
              body.current?.focus()
            }}
          />
        </label>
        {nameless && (
          <p id="nameless" role="alert" className="label mt-1 text-stuck">
            {m.first_nameless()}
          </p>
        )}
        <textarea
          ref={body}
          value={draft.text}
          aria-label={m.first_letter()}
          placeholder={m.first_letter_hint()}
          className={cn("letter mt-4 block field-sizing-content min-h-30 w-full resize-none", bare)}
          onChange={(e) => pen({ text: e.target.value })}
        />
        <div className="mt-4 grid justify-items-end">
          <input
            value={draft.sign}
            maxLength={40}
            aria-label={m.first_sign()}
            placeholder={m.first_sign()}
            // oxlint-disable-next-line jsx-a11y/autocomplete-valid -- it is, in HTML's list
            autoComplete="given-name"
            className={cn("letter w-48 text-right max-md:h-11", bare)}
            onChange={(e) => pen({ sign: e.target.value })}
          />
          <p className="note flex items-center text-muted-foreground">
            <input
              value={draft.place}
              maxLength={40}
              aria-label={m.first_place()}
              placeholder={m.first_place_hint()}
              autoComplete="off"
              className={cn(
                "field-sizing-content max-w-56 text-right max-md:h-11 max-md:max-w-40",
                bare,
              )}
              onChange={(e) => pen({ place: e.target.value })}
            />
            <span className="whitespace-pre">
              {m.first_dateline({ place: "", date: date(today, zone) })}
            </span>
          </p>
        </div>
      </div>
      {who && (
        <label className="mt-2.5 grid gap-3 border bg-card px-11 py-7 max-md:px-5 max-md:py-5">
          <span className="ui-strong">{name ? m.first_who_named({ name }) : m.first_who()}</span>
          <textarea
            ref={about}
            value={draft.about}
            placeholder={m.first_who_hint()}
            className={cn(
              "message block field-sizing-content max-h-80 min-h-19.5 w-full resize-none",
              bare,
            )}
            onChange={(e) => pen({ about: e.target.value })}
          />
        </label>
      )}
      <div className="mt-3 flex items-center gap-1">
        {!who && (
          <Button
            variant="ghost"
            className="-ml-2.5 text-muted-foreground max-md:h-11"
            onClick={() => setWho(true)}
          >
            <UserRound />
            {m.first_add_who()}
          </Button>
        )}
        <Button type="submit" disabled={busy} className="ml-auto max-md:h-11">
          {draft.text.trim() ? m.first_send() : m.first_wake()}
        </Button>
      </div>
    </form>
  )
}

/** For how long already, once it takes longer than one would wait without a
 * word. */
function Slow({ from }: { from: number }) {
  const [seconds, setSeconds] = useState(() => Math.floor((Date.now() - from) / 1000))
  useEffect(() => {
    const timer = setInterval(() => setSeconds(Math.floor((Date.now() - from) / 1000)), 1000)
    return () => clearInterval(timer)
  }, [from])
  if (seconds < 15) return null
  return (
    <span className="tabular-nums">
      {seconds < 60
        ? m.first_slow_seconds({ seconds })
        : m.first_slow_minutes({ minutes: Math.floor(seconds / 60), seconds: seconds % 60 })}
    </span>
  )
}
