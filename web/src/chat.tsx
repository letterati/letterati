import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Light, Message, Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowDown, ArrowLeft } from "lucide-react"
import {
  type RefObject,
  useCallback,
  useEffect,
  useLayoutEffect,
  useReducer,
  useRef,
  useState,
} from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { Composer } from "@/composer"
import { Elapsed } from "@/elapsed"
import { Written } from "@/letter"
import { api } from "@/lib/agents"
import { locale } from "@/lib/look"
import { explain } from "@/lib/models"
import { type Line, lines } from "@/lib/lines"
import { discard, older, send, useOutbox, useTalk } from "@/lib/talk"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import { ReadToHere } from "@/read"
import { Button, buttonVariants } from "@/ui/button"

const still = matchMedia("(prefers-reduced-motion: reduce)")

/** The conversation with an agent, once the first words are said. */
export function Chat({ agent }: { agent: Agent }) {
  const live = useRef<HTMLSpanElement>(null)
  const working = agent.workingSince
  // Asked to be still, the light is drawn only when the page is: it has to
  // follow the portrait as that scrolls.
  const [, draw] = useReducer((n: number) => n + 1, 0)
  return (
    <div className="relative isolate grid h-full grid-cols-[minmax(0,1fr)] grid-rows-[auto_minmax(0,1fr)_auto]">
      <Light kind="near" source={live} name={agent.name} hue={agent.hue} working={!!working} />
      <header className="flex h-14 items-center gap-2.5 border-b bg-background px-5 max-md:px-3.5">
        <Link
          to="/"
          aria-label={m.nav_back()}
          className={cn(
            buttonVariants({ variant: "ghost", size: "icon" }),
            "-mr-1.5 -ml-2 size-11 md:hidden",
          )}
        >
          <ArrowLeft />
        </Link>
        <Seal name={agent.name} hue={agent.hue} size={30} />
        <h1 className="ui-strong min-w-0 flex-1 truncate">{agent.name}</h1>
      </header>
      <Said agent={agent} live={live} moved={() => still.matches && draw()} />
      <footer className="overflow-hidden bg-linear-to-t from-background from-80% px-6 pb-5 [scrollbar-gutter:stable_both-edges] max-md:px-3.5 max-md:pb-3.5">
        <div className="mx-auto max-w-190">
          <div className="flex min-h-2 items-center gap-2.5 text-muted-foreground">
            <output className="label min-w-0 flex-1 truncate text-foreground">
              {working && m.chat_writing({ name: agent.name })}
            </output>
            {working && (
              <span className="label py-1.5">
                <Elapsed from={timestampMs(working)} />
              </span>
            )}
          </div>
          {!working && <Trouble agent={agent} />}
          <Composer
            agent={agent}
            placeholder={working ? m.chat_say_more() : m.chat_say({ name: agent.name })}
          />
        </div>
      </footer>
    </div>
  )
}

/** Why it does not answer. */
function Trouble({ agent }: { agent: Agent }) {
  const [busy, setBusy] = useState(false)
  if (!agent.problem) return null
  async function again() {
    setBusy(true)
    // Should the core not hear it, the agent tries again on its own.
    await api.tryAgain({}).catch(() => {})
    setBusy(false)
  }
  return (
    <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2 bg-stuck/8 py-2.5 pr-2.5 pl-3.5">
      <div className="grid min-w-60 flex-1 gap-1">
        <Why reason={explain(agent.problem)} />
        <p className="caption text-muted-foreground">{m.first_tries_again()}</p>
      </div>
      <div className="flex gap-2">
        <Link to="/settings" className={cn(buttonVariants({ variant: "ghost" }), "max-md:h-11")}>
          {m.nav_settings()}
        </Link>
        <Button
          variant="outline"
          className="max-md:h-11"
          disabled={busy}
          onClick={() => void again()}
        >
          {m.first_again()}
        </Button>
      </div>
    </div>
  )
}

function Said({
  agent,
  live,
  moved,
}: {
  agent: Agent
  live: RefObject<HTMLSpanElement | null>
  moved(): void
}) {
  const conversation = agent.mainConversationId
  const talk = useTalk(conversation)
  const sent = useOutbox(conversation)
  const all = lines(talk?.events ?? [], sent)
  const { box, body, far, down, scrolled, state } = useScroll(all, conversation, talk?.more)

  // The light stands beside the words the agent said last, or where the next
  // ones will come.
  const lit =
    agent.workingSince && all.at(-1)?.own === false ? all.findLastIndex((l) => !l.follows) : -1
  const from = { name: agent.name, hue: agent.hue }

  return (
    <div className="relative min-h-0">
      <div
        ref={box}
        onScroll={() => {
          scrolled()
          moved()
        }}
        className="h-full overflow-y-auto px-6 pt-7 pb-6 [overflow-anchor:none] [scrollbar-gutter:stable_both-edges] max-md:px-3.5 max-md:pt-5"
      >
        <div
          ref={body}
          role="log"
          aria-label={agent.name}
          className="relative mx-auto grid min-h-full max-w-190 grid-cols-[minmax(0,1fr)] content-end gap-5"
        >
          {talk?.more && state === "failed" && (
            <p className="label text-center text-muted-foreground">{m.chat_older_failed()}</p>
          )}
          {all.map((line, i) => (
            <Row key={line.key} line={line} from={from} live={i === lit ? live : undefined} />
          ))}
          {agent.workingSince && lit < 0 && (
            <Message from={from} unnamed portraitRef={live}>
              {/* Its line, so that the page does not move when the words come. */}
              <p aria-hidden>{"\u00a0"}</p>
            </Message>
          )}
          <ReadToHere agent={agent} />
        </div>
      </div>
      {far && (
        <Button
          variant="outline"
          className="absolute bottom-3 left-1/2 -translate-x-1/2 bg-card shadow-md max-md:h-11"
          onClick={() => down("smooth")}
        >
          <ArrowDown />
          {m.chat_newest()}
        </Button>
      )}
    </div>
  )
}

function Row({
  line,
  from,
  live,
}: {
  line: Line
  from: { name: string; hue?: number }
  live?: RefObject<HTMLSpanElement | null>
}) {
  const { own, sent, event } = line
  const state = sent && (sent.failed ? "failed" : "sending")
  return (
    <div className={cn(line.follows && "-mt-3")}>
      <Message
        {...(own ? {} : { from, follows: line.follows, unnamed: true, portraitRef: live })}
        date={line.last ? when(line.at) : undefined}
        state={state}
      >
        {event?.body.case === "letter" ? (
          <Written letter={event.body.value} at={line.at} zone={event.timeZone} small />
        ) : (
          <p className="whitespace-pre-wrap">{line.text}</p>
        )}
      </Message>
      {sent?.failed && (
        <div className="mt-1 flex justify-end gap-1">
          <Button
            variant="ghost"
            size="sm"
            className="text-muted-foreground max-md:h-11"
            onClick={() => discard(sent.id)}
          >
            {m.chat_discard()}
          </Button>
          <Button
            variant="outline"
            size="sm"
            className="max-md:h-11"
            onClick={() => void send(sent)}
          >
            {m.chat_send_again()}
          </Button>
        </div>
      )}
    </div>
  )
}

/** The time alone today, and with its day before that. */
function when(at: number) {
  const then = new Date(at)
  const now = new Date()
  const time = { hour: "numeric", minute: "2-digit" } as const
  if (then.toDateString() === now.toDateString()) return then.toLocaleTimeString(locale.get(), time)
  const day = { month: "long", day: "numeric", ...time } as const
  return then.toLocaleString(
    locale.get(),
    then.getFullYear() === now.getFullYear() ? day : { year: "numeric", ...day },
  )
}

/** Stays with the newest words unless one has gone up to read, and fetches
 * older ones as one comes near the first. */
function useScroll(all: Line[], conversation: string, more = false) {
  const box = useRef<HTMLDivElement>(null)
  const body = useRef<HTMLDivElement>(null)
  const stick = useRef(true)
  /** How it was measured last, to tell the reader's scrolling from the page's
   * own growth. */
  const size = useRef("")
  const height = useRef(0)
  const top = useRef<string>(undefined)
  const [far, setFar] = useState(false)
  const [state, setState] = useState<"idle" | "loading" | "failed">("idle")

  const down = useCallback((behavior: ScrollBehavior = "instant") => {
    box.current?.scrollTo({ top: box.current.scrollHeight, behavior })
  }, [])

  useLayoutEffect(() => {
    down()
    const seen = new ResizeObserver(() => {
      const b = box.current!
      size.current = `${b.scrollHeight} ${b.clientHeight}`
      if (stick.current) down()
    })
    seen.observe(body.current!)
    seen.observe(box.current!)
    return () => seen.disconnect()
  }, [down])

  const first = all[0]?.key
  const last = all.at(-1)
  // What was added above pushes down what one is reading.
  useLayoutEffect(() => {
    const b = box.current!
    if (top.current !== first && !stick.current) b.scrollTop += b.scrollHeight - height.current
    top.current = first
    height.current = b.scrollHeight
  })
  const said = last?.own ? last.key : undefined
  useEffect(() => {
    if (!said) return
    stick.current = true
    down()
  }, [said, down])

  function scrolled() {
    const b = box.current!
    const off = b.scrollHeight - b.scrollTop - b.clientHeight
    if (size.current === `${b.scrollHeight} ${b.clientHeight}`) stick.current = off < 40
    setFar(off > 240)
    if (more && state !== "loading" && b.scrollTop < 400) {
      setState("loading")
      older(conversation).then(
        () => setState("idle"),
        () => setState("failed"),
      )
    }
  }
  return { box, body, far, down, scrolled, state }
}
