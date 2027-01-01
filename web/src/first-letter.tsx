import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Code, ConnectError } from "@connectrpc/connect"
import { Light, Logo, Seal } from "@letterati/react"
import { Link, Navigate, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft, ChevronDown, Settings, Undo2, UserRound } from "lucide-react"
import {
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
  type SubmitEvent,
  useEffect,
  useRef,
  useState,
} from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import { machineName, MachineRow, type OwnMachine, useOwnMachine } from "@/first-machine"
import { ModelRow, type OwnModel, useByDefault, useOwnModel } from "@/first-model"
import { Composer } from "@/composer"
import { Slow } from "@/elapsed"
import { Files } from "@/files"
import { date, type Sheet, Written } from "@/letter"
import { api, write } from "@/lib/agents"
import { type Draft, isBlank, pen, useDraft } from "@/lib/draft"
import { type Kept, keptOf } from "@/lib/files"
import { locale, touch } from "@/lib/look"
import { explain, type Reason, reason } from "@/lib/models"
import { portraitOf } from "@/lib/portrait"
import { refusal } from "@/lib/spaces"
import { say, useTalk, zone } from "@/lib/talk"
import { useNamed, Why } from "@/models"
import { m } from "@/paraglide/messages"
import { useSeen } from "@/read"
import { Button, buttonVariants } from "@/ui/button"

/** An agent is woken by a letter, whose form already asks for all that is
 * needed: whom it is to, who signs, where and when. The page stays the same
 * one until the agent has spoken, so that its light can run on. */
export function FirstLetter({ id, agents }: { id: string; agents: Agent[] }) {
  const agent = agents.find((a) => a.id === id)
  const alone = agents.every((a) => a === agent)
  const events = useTalk(agent?.mainConversationId)?.events
  const draft = useDraft(id)
  const first = events?.find((e) => e.body.case === "letter")
  const sent = first?.body.case === "letter" ? first.body.value : undefined
  // The one just sent is still at hand until the core shows it, and the page
  // need not go blank in between.
  const letter: Sheet | undefined =
    sent ?? (draft && !isBlank(draft) ? { ...draft, to: draft.name } : undefined)
  const returned = !!agent?.problem && !agent.awake
  const unprepared = useUnprepared(agents.length === 0, draft)
  const lost = returned && !draft
  // This browser may not be the one it was written in.
  useEffect(() => {
    if (!lost || !sent) return
    const { to: name, text, sign, place } = sent
    const { about, chat } = agent
    pen(id, { name, text, sign, place, about, model: chat?.models[0] })
  }, [lost, sent, id, agent])

  if (lost || unprepared === undefined) return null
  if (unprepared) return <Navigate to="/" replace />
  if (!agent || returned)
    return (
      <Page
        alone={alone}
        name={draft?.name.trim() ?? ""}
        state="writing"
        back={agents.length === 0}
        status={returned && <span className="text-stuck">{m.first_failed()}</span>}
      >
        {() => (
          <Writing
            id={id}
            agent={agent}
            alone={alone}
            trouble={returned ? explain(agent.problem!) : undefined}
          />
        )}
      </Page>
    )
  if (!letter) return null

  const said = (events ?? []).flatMap((e) =>
    e.body.case === "message" && e.agentId === agent.id
      ? [{ key: String(e.id), text: e.body.value.text, files: e.body.value.files.map(keptOf) }]
      : [],
  )
  const since = agent.workingSince ?? first?.at
  if (said.length === 0 && (!agent.awake || agent.workingSince))
    return (
      <Page
        alone={alone}
        name={agent.name}
        state="reading"
        status={
          <>
            {m.first_reading()}
            {since && <Slow from={timestampMs(since)} />}
          </>
        }
      >
        {({ box }) => (
          <div ref={box} className={cn(sheet, "mt-7 w-full max-w-150")}>
            <Written
              letter={letter}
              at={first?.at && timestampMs(first.at)}
              zone={first?.timeZone}
            />
          </div>
        )}
      </Page>
    )
  const trouble = agent.problem && !agent.workingSince ? explain(agent.problem) : undefined
  return (
    <Page
      alone={alone}
      name={agent.name}
      hue={agent.hue}
      avatarFileId={agent.avatarFileId}
      state="met"
      status={met(agent, said.length > 0)}
    >
      {({ portrait, box, words }) => (
        <>
          {(said.length > 0 || trouble) && (
            <div
              ref={words}
              className="mt-9 grid max-w-[min(34em,100%)] justify-items-center gap-8 text-center text-[20px] max-md:mt-7 max-md:text-[18px]"
            >
              {said.length > 0 && (
                <Words said={said} id={agent.mainConversationId} unread={agent.unread} />
              )}
              {trouble && (
                <div className="grid gap-3">
                  <Why reason={trouble} />
                  <p className="label text-muted-foreground">{m.first_tries_again()}</p>
                </div>
              )}
            </div>
          )}
          <div ref={box} className="mt-10 w-full max-w-165 max-md:mt-8">
            <Composer
              draft={agent.mainConversationId}
              near={[agent.mainConversationId]}
              name={agent.name}
              hue={agent.hue}
              working={!!agent.workingSince}
              from={portrait}
              placeholder={said.length > 0 ? m.first_answer() : m.first_speak()}
              send={(text, to, files) => say(agent.mainConversationId, text, to, files)}
            />
          </div>
        </>
      )}
    </Page>
  )
}

/** Whether what the first agent needs is still to be seen to, which has a page of its own
 * before this one. Once the letter is being written, nobody is led away from it. */
function useUnprepared(first: boolean, draft?: Draft) {
  const model = useOwnModel(undefined, false)
  const machine = useOwnMachine(draft ?? empty)
  const [writing, setWriting] = useState(!first)
  const ready = model.ready && machine.ready
  if (ready && !writing) setWriting(true)
  if (writing || ready) return false
  return model.known && machine.known ? true : undefined
}

interface Spoken {
  /** Its event. */
  key: string
  text: string
  files: Kept[]
}

/** What it said until the user answers. */
function Words({ said, id, unread }: { said: Spoken[]; id: string; unread: number }) {
  const box = useRef<HTMLDivElement>(null)
  useSeen(box, id, unread)
  return (
    <div
      ref={box}
      className="message grid gap-4 text-[1em]! leading-[1.7]! text-balance break-words whitespace-pre-line"
    >
      {said.map(({ key, text, files }) => (
        <div key={key} data-news={key} className="grid gap-4">
          {text && <p>{text}</p>}
          {files.length > 0 && (
            <div className="justify-self-center text-left">
              <Files files={files} />
            </div>
          )}
        </div>
      ))}
    </div>
  )
}

function met(agent: Agent, spoke: boolean) {
  if (!spoke && !agent.problem) return m.first_silent()
  return agent.hue === undefined ? m.first_met() : m.first_colour()
}

/** The letter while it is written, and when it came back unread. */
function Writing({
  id,
  agent,
  alone,
  trouble,
}: {
  id: string
  /** Once it was sent. */
  agent?: Agent
  alone: boolean
  trouble?: Reason
}) {
  const navigate = useNavigate()
  const draft = useDraft(id) ?? empty
  // The only agent has the default, which was chosen before the letter. Another's model
  // is its own affair, and nobody else's changes.
  const model = useOwnModel(draft.model, !alone || !!agent?.chat)
  const machine = useOwnMachine(draft)
  const first = alone && !agent
  const [missing, setMissing] = useState(false)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<Reason>()
  const [incomplete, setIncomplete] = useState(false)
  const top = useRef<HTMLInputElement>(null)
  const body = useRef<HTMLTextAreaElement>(null)
  const name = draft.name.trim()
  const wordless = !draft.text.trim()

  async function send() {
    if (busy) return
    // Nobody is met without a name, nor without a letter.
    if (!name || wordless) {
      setIncomplete(true)
      ;(name ? body : top).current?.focus()
      return
    }
    // A machine that was connected before may well be away for a moment now, and the
    // letter does not wait for it.
    if (first && !(model.ready && (machine.own || machine.ready))) return navigate({ to: "/" })
    if (!model.ready || (!agent && !machine.ready)) return setMissing(true)
    setMissing(false)
    setBusy(true)
    setFailed(undefined)
    try {
      await write({
        agentId: id,
        letter: { to: name, text: draft.text, sign: draft.sign, place: draft.place },
        about: draft.about,
        model: model.model,
        own: machine.own,
        language: locale.get(),
        timeZone: zone,
      })
    } catch (error) {
      const { code } = ConnectError.from(error)
      const why = reason(error)
      const space = refusal(error)
      if (why || space.kind) setFailed(why ?? space)
      // Sent from another page, it is on its way, and this one will show it.
      else if (code !== Code.FailedPrecondition)
        setFailed({
          text:
            code === Code.InvalidArgument
              ? m.first_too_long()
              : code === Code.AlreadyExists
                ? m.agent_taken()
                : m.models_failed(),
        })
    }
    setBusy(false)
  }

  async function withdraw() {
    setBusy(true)
    setFailed(undefined)
    try {
      // The page goes as soon as it hears that the agent has gone.
      await api.withdrawLetter({ agentId: id })
    } catch (error) {
      if (ConnectError.from(error).code !== Code.FailedPrecondition)
        setFailed({ text: m.models_failed() })
      setBusy(false)
    }
  }

  return (
    <div className="mt-7 w-full max-w-150">
      <Write
        id={id}
        draft={draft}
        top={top}
        body={body}
        nameless={incomplete && !name}
        wordless={incomplete && wordless}
        busy={busy || !model.known || !machine.known}
        send={() => void send()}
      />
      {failed && (
        <div className="mt-3">
          <Why reason={failed} />
        </div>
      )}
      {agent ? (
        <div className="mt-7">
          <ModelRow
            own={model}
            choose={(to) => pen(id, { model: to })}
            wanted={missing}
            trouble={trouble}
          >
            {trouble && model.ready && (
              <Button
                variant="outline"
                className="max-md:h-11"
                disabled={busy}
                onClick={() => void send()}
              >
                {m.first_again()}
              </Button>
            )}
          </ModelRow>
        </div>
      ) : (
        !first && <Needs id={id} model={model} machine={machine} missing={missing} />
      )}
      {agent && !alone && (
        <Button
          variant="ghost"
          className="-ml-2.5 text-muted-foreground max-md:h-11"
          disabled={busy}
          onClick={() => void withdraw()}
        >
          <Undo2 />
          {m.first_withdraw()}
        </Button>
      )}
    </div>
  )
}

/** What a later agent gets, which is its own affair. Most letters go without a look at it,
 * so it is one line until somebody wants it otherwise, or something is missing. */
function Needs({
  id,
  model,
  machine,
  missing,
}: {
  id: string
  model: OwnModel
  machine: OwnMachine
  /** The letter was to go, and cannot. */
  missing: boolean
}) {
  const [open, setOpen] = useState(false)
  const named = useNamed()
  const byDefault = useByDefault()
  if (!model.known || !machine.known) return null
  if (!open && !missing)
    return (
      <Button
        variant="ghost"
        className="mt-3 -ml-2.5 max-w-full min-w-0 text-muted-foreground max-md:h-11"
        aria-expanded={false}
        onClick={() => setOpen(true)}
      >
        <span className="truncate">
          {m.first_needs({
            model: model.model ? named(model.model).label : byDefault,
            machine: machineName(machine),
          })}
        </span>
        <ChevronDown />
      </Button>
    )
  return (
    <div className="mt-7">
      <ModelRow own={model} choose={(to) => pen(id, { model: to })} wanted={missing} />
      <MachineRow machine={machine} choose={(to) => pen(id, to)} wanted={missing} />
    </div>
  )
}

const empty: Draft = { name: "", text: "", sign: "", place: "", about: "" }

type Place = RefObject<HTMLElement | null>

/** The portrait with its light, which stays while the rest changes. Before
 * the agent wakes nobody is there, so the light is only engraved. Then it
 * falls on the letter, and the portrait moves to the middle. */
export function Page({
  alone,
  name,
  hue,
  avatarFileId,
  state,
  status,
  back,
  corner,
  children,
}: {
  /** There is no other agent, and no list beside it. */
  alone: boolean
  name: string
  hue?: number
  avatarFileId?: string
  state: "before" | "writing" | "reading" | "met"
  status: ReactNode
  /** What was seen to before the letter can be seen to again. */
  back?: boolean
  /** Stands beside the way to the settings, where there is no list beside the page. */
  corner?: ReactNode
  children(at: {
    portrait: Place
    box: RefObject<HTMLDivElement | null>
    words: RefObject<HTMLDivElement | null>
  }): ReactNode
}) {
  const portrait = useRef<HTMLSpanElement>(null)
  const title = useRef<HTMLDivElement>(null)
  const words = useRef<HTMLDivElement>(null)
  const box = useRef<HTMLDivElement>(null)
  const scroller = useRef<HTMLDivElement>(null)
  const before = state === "before"
  const writing = before || state === "writing"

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
            // Above a letter that nobody has sent there is nothing to keep clear of.
            clear={status || state !== "writing" ? [title, words] : words}
            into={box}
            name={name}
            hue={hue}
            asleep={writing}
            working={state === "reading"}
          />
        </div>
        {alone && writing && (
          <div className="absolute top-5 left-7 z-10 flex h-8 items-center gap-2 max-md:top-2 max-md:left-4 max-md:h-11">
            {back && (
              <Link
                to="/"
                aria-label={m.first_back()}
                className={cn(
                  buttonVariants({ variant: "ghost", size: "icon" }),
                  "-ml-2 text-muted-foreground max-md:size-11",
                )}
              >
                <ArrowLeft />
              </Link>
            )}
            <Logo kind="lockup" height={24} dot={false} />
          </div>
        )}
        {alone ? (
          <div className="absolute top-5 right-5 z-10 flex items-center gap-1 max-md:top-2 max-md:right-2">
            {corner}
            <Link
              to="/settings"
              className={cn(
                buttonVariants({ variant: "ghost" }),
                "text-muted-foreground max-md:h-11",
              )}
            >
              <Settings />
              {m.nav_settings()}
            </Link>
          </div>
        ) : (
          <Link
            to="/"
            aria-label={m.nav_back()}
            className={cn(
              buttonVariants({ variant: "ghost", size: "icon" }),
              "absolute top-1.5 left-1.5 z-10 size-11 md:hidden",
            )}
          >
            <ArrowLeft />
          </Link>
        )}
        <div
          className={cn(
            "grid grid-cols-[minmax(0,1fr)] justify-items-center px-6 pb-14 transition-[padding] duration-1100 ease-[cubic-bezier(.3,0,.15,1)] motion-reduce:transition-none max-md:px-3.5",
            writing ? "pt-[clamp(56px,10.5vh,150px)] max-md:pt-16" : "pt-[24vh] max-md:pt-[20vh]",
          )}
        >
          <div className="grid h-25 place-items-center">
            {name ? (
              <Seal
                {...portraitOf({ name, hue, avatarFileId })}
                size={100}
                filled={!writing}
                portraitRef={portrait}
                className="duration-1000"
              />
            ) : (
              <span
                ref={portrait}
                className="size-25 rounded-full border border-dashed border-input"
              />
            )}
          </div>
          <div ref={title} className="mt-3 grid max-w-150 justify-items-center text-center">
            {before && <h1 className="heading-2">{m.first_before()}</h1>}
            {!writing && <h1 className="heading-2">{name}</h1>}
            <output className="ui text-muted-foreground">{status}</output>
          </div>
          {children({ portrait, box, words })}
        </div>
      </div>
    </div>
  )
}

const sheet = "border bg-card px-11 pt-9 pb-8 max-md:px-5 max-md:pt-6 max-md:pb-6"
const bare = "bg-transparent outline-none placeholder:text-muted-foreground/75"

function Write({
  id,
  draft,
  top,
  body,
  nameless,
  wordless,
  busy,
  send,
}: {
  id: string
  draft: Draft
  top: RefObject<HTMLInputElement | null>
  body: RefObject<HTMLTextAreaElement | null>
  nameless: boolean
  wordless: boolean
  busy: boolean
  send(): void
}) {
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
            aria-required
            aria-invalid={nameless || undefined}
            autoComplete="off"
            placeholder={m.first_name_hint()}
            className={cn("min-w-0 flex-1 aria-invalid:placeholder:text-stuck", bare)}
            onChange={(e) => pen(id, { name: e.target.value })}
            onKeyDown={(e) => {
              if (e.key !== "Enter" || e.nativeEvent.isComposing || e.metaKey || e.ctrlKey) return
              e.preventDefault()
              body.current?.focus()
            }}
          />
        </label>
        <textarea
          ref={body}
          value={draft.text}
          aria-label={m.first_letter()}
          aria-required
          aria-invalid={wordless || undefined}
          placeholder={m.first_letter_hint()}
          className={cn(
            "letter mt-4 block field-sizing-content min-h-30 w-full resize-none aria-invalid:placeholder:text-stuck",
            bare,
          )}
          onChange={(e) => pen(id, { text: e.target.value })}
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
            onChange={(e) => pen(id, { sign: e.target.value })}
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
              onChange={(e) => pen(id, { place: e.target.value })}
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
            onChange={(e) => pen(id, { about: e.target.value })}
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
          {m.first_send()}
        </Button>
      </div>
    </form>
  )
}
