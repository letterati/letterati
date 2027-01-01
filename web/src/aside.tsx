import { Tabs } from "@base-ui/react/tabs"
import { useLocation, useNavigate, useRouter, useSearch } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft, PanelRight } from "lucide-react"
import {
  type KeyboardEvent,
  type PointerEvent,
  type ReactNode,
  type RefObject,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react"
import { flushSync } from "react-dom"

import { Changes } from "@/aside-changes"
import { Details } from "@/aside-details"
import { Files } from "@/aside-files"
import { type Of, StepsOf } from "@/aside-steps"
import { Terminals } from "@/aside-terminal"
import { useWork, Work } from "@/aside-work"
import { besides, fitting, kept, look, narrowest, atStep, type Tab, useView } from "@/lib/aside"
import { touch } from "@/lib/look"
import type { Person } from "@/lib/mention"
import type { Place } from "@/lib/marks"
import { addLine } from "@/lib/places"
import type { Quote } from "@/lib/quote"
import type { StepAt } from "@/lib/steps"
import { isToggle } from "@/lib/terminal-page"
import type { Turns } from "@/lib/weave"
import { readAgain } from "@/lib/workplace"
import { m } from "@/paraglide/messages"
import { Opening } from "@/place-name"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { Button } from "@/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/ui/tooltip"

/** Where the side, the least of a conversation and the least of the pane fit beside
 * each other. The same as Tailwind's lg. */
const wide = matchMedia("(width >= 64rem)")
const watchWide = (changed: () => void) => {
  wide.addEventListener("change", changed)
  return () => wide.removeEventListener("change", changed)
}

declare module "@tanstack/react-router" {
  interface HistoryState {
    /** The page before this one is the same without the pane. */
    pane?: boolean
    /** How many pages of subagents were opened over the conversation, one after the
     * other, and which one the last of them went over. */
    agents?: number
    over?: string
  }
}

const id = "room-pane"

/** A subagent as an address names it. */
const named = ({ turnId, stepId }: StepAt) => `${turnId}.${stepId}`
function told(name: string | undefined): StepAt | undefined {
  const [, turnId, stepId] = /^([0-9a-f-]{36})\.([1-9]\d{0,17})$/.exec(name ?? "") ?? []
  return turnId && stepId ? { turnId, stepId: BigInt(stepId) } : undefined
}

export interface Pane {
  shown: boolean
  /** Its own parts are open, whether or not a subagent is in front of them. */
  tabs: boolean
  /** The subagent whose page is open in it. */
  agent?: StepAt
  /** That page lies over the conversation, though there is room beside it. */
  big: boolean
  setBig(big: boolean): void
  /** Opens the page of a subagent, over the one there is. */
  openAgent(place: StepAt): void
  /** Puts another in the place of the one there is. */
  turnTo(place: StepAt): void
  /** Goes to the one that sent out the one there is. */
  backTo(place: StepAt): void
  closeAgent(): void
  /** It lies over the conversation, since there is no room beside it. */
  covers: boolean
  open(tab?: Tab): void
  /** Opens a file that the words of a message name, at the line they name. */
  openPlace(place: Place): void
  close(): void
  /** Uncovers the conversation, if it is covered, and then does something there. */
  leave(then: () => void): void
  /** Where the conversation is. */
  talk: RefObject<HTMLDivElement | null>
  /** Gives back the focus once the conversation is uncovered. */
  uncovered(): void
}

/** The pane beside a room. Where it has a place of its own, the device remembers
 * whether it is open; where it covers the conversation, it is a page to go back
 * from. The page of a subagent takes its place for a while. */
export function usePane(room: string): Pane {
  const beside = useSyncExternalStore(watchWide, () => wide.matches)
  const { open } = kept.use()
  const asked = useSearch({ from: "/rooms/$roomId", select: (s) => !!s.pane })
  const pushed = useLocation({ select: (l) => !!l.state.pane })
  const navigate = useNavigate()
  const router = useRouter()
  const { history } = router
  const address = useSearch({ from: "/rooms/$roomId", select: (s) => s.agent })
  const [held, setHeld] = useState<StepAt>()
  const [large, setBig] = useState(false)
  const agent = useMemo(() => told(address) ?? held, [address, held])
  const talk = useRef<HTMLDivElement>(null)
  const from = useRef<Element>(null)
  const next = useRef<() => void>(undefined)
  const tabs = beside ? open : asked
  const shown = tabs || !!agent
  const big = beside && large && !!agent

  // In a window that became wider it goes on beside the conversation.
  // By its name, since the address is read anew each time.
  if (beside && agent && address && address !== (held && named(held))) setHeld(agent)
  useEffect(() => {
    if (beside && address) void navigate({ to: ".", search: {}, replace: true })
  }, [beside, address, navigate])

  // What it was opened with is there to go on from, which may be in the pane.
  const had = useRef(agent)
  useEffect(() => {
    if (had.current && !agent && beside && document.activeElement === document.body)
      (from.current as HTMLElement | null)?.focus({ preventScroll: true })
    had.current = agent
  }, [agent, beside])

  function drop() {
    setHeld(undefined)
    setBig(false)
  }
  function closeAgent() {
    drop()
    if (!address) return
    const { agents } = router.state.location.state
    if (agents) history.go(-agents)
    else void navigate({ to: ".", search: {}, replace: true })
  }
  function close() {
    if (agent && !beside) return closeAgent()
    drop()
    if (beside) kept.change((now) => ({ ...now, open: false }))
    else if (pushed) history.back()
    else void navigate({ to: ".", search: {}, replace: true })
  }
  /** In the place of the one there is. */
  function turnTo(place: StepAt) {
    if (!address) return setHeld(place)
    const { state } = router.state.location
    void navigate({ to: ".", search: { agent: named(place) }, state, replace: true })
  }
  function openTabs(tab?: Tab) {
    if (tab) look(room, { tab })
    drop()
    if (tabs) return
    if (beside) return kept.change((now) => ({ ...now, open: true }))
    from.current = document.activeElement
    void navigate({ to: ".", search: { pane: true }, state: { pane: true } })
  }
  return {
    shown,
    tabs,
    covers: shown && !beside,
    talk,
    agent,
    big,
    setBig,
    openAgent(place) {
      if (!agent) from.current = document.activeElement
      if (beside) return setHeld(place)
      if (named(place) === address) return
      const { agents = 0 } = router.state.location.state
      void navigate({
        to: ".",
        search: { agent: named(place) },
        state: { agents: agents + 1, over: address },
      })
    },
    turnTo,
    backTo(place) {
      if (address && router.state.location.state.over === named(place)) history.back()
      else turnTo(place)
    },
    closeAgent,
    open: openTabs,
    openPlace(sought) {
      look(room, { sought })
      openTabs("files")
    },
    close,
    leave(then) {
      setBig(false)
      if (beside || !shown) return then()
      next.current = then
      close()
    },
    uncovered() {
      const then = next.current
      next.current = undefined
      const back = from.current?.isConnected
        ? from.current
        : talk.current?.querySelector(`[aria-controls=${id}]`)
      if (then) then()
      else (back as HTMLElement | null)?.focus({ preventScroll: true })
    },
  }
}

/** Opens the pane, and shuts it again. */
export const PaneButton = ({ pane: { tabs, open, close } }: { pane: Pane }) => (
  <Tooltip>
    <TooltipTrigger
      render={
        <Button
          variant="ghost"
          size="icon"
          aria-label={m.aside_title()}
          aria-expanded={tabs}
          aria-controls={id}
          className="-mr-2 max-md:size-11 pointer-coarse:size-11"
          onClick={() => (tabs ? close() : open())}
        />
      }
    >
      <PanelRight />
    </TooltipTrigger>
    <TooltipContent>{m.aside_title()}</TooltipContent>
  </Tooltip>
)

/** A conversation and the pane, beside it or over it. */
export function Beside({
  pane,
  aside,
  page,
  children,
}: {
  pane: Pane
  aside: ReactNode
  /** What stands in front of that. */
  page?: ReactNode
  children: ReactNode
}) {
  const { shown, covers, big, talk, uncovered, openPlace } = pane
  const over = covers || big
  const box = useRef<HTMLDivElement>(null)
  const side = useRef<HTMLElement>(null)
  const [room, setRoom] = useState(0)
  const [drawn, setDrawn] = useState<number>()
  const { width } = kept.use()
  // What was unfolded and scrolled to is still there when it is opened again.
  const [begun, setBegun] = useState(shown)
  if (shown && !begun) setBegun(true)

  useLayoutEffect(() => {
    const measure = () => setRoom(box.current!.clientWidth)
    measure()
    const seen = new ResizeObserver(measure)
    seen.observe(box.current!)
    return () => seen.disconnect()
  }, [])

  const back = useRef(uncovered)
  useEffect(() => {
    back.current = uncovered
  })
  useEffect(() => {
    if (!covers) return
    side.current?.querySelector<HTMLElement>("[data-back]")?.focus()
    return () => back.current()
  }, [covers])

  return (
    <div ref={box} className="relative flex h-full min-w-0">
      <div ref={talk} inert={over} className="h-full min-w-0 flex-1">
        <Opening value={openPlace}>{children}</Opening>
      </div>
      {begun && (
        <aside
          ref={side}
          id={id}
          aria-label={m.aside_title()}
          hidden={!shown}
          data-drawn={drawn !== undefined || undefined}
          style={over ? undefined : { width: fitting(room, drawn ?? width) }}
          className={cn(
            "flex h-full min-h-0 flex-col bg-background",
            over ? "absolute inset-0 z-30" : "relative shrink-0 border-l",
          )}
        >
          {!over && (
            <Edge
              now={fitting(room, drawn ?? width)}
              most={Math.max(narrowest, room - besides)}
              draw={setDrawn}
              set={(to) => {
                setDrawn(undefined)
                kept.change((all) => ({ ...all, width: to }))
              }}
            />
          )}
          {page}
          <div hidden={!!page} className="flex min-h-0 flex-1 flex-col">
            {aside}
          </div>
        </aside>
      )}
    </div>
  )
}

/** The edge one draws to make the pane wider or narrower. */
function Edge({
  now,
  most,
  draw,
  set,
}: {
  now: number
  most: number
  draw(width: number | undefined): void
  set(width: number): void
}) {
  const from = useRef<{ x: number; width: number }>(undefined)
  const within = (width: number) => Math.round(Math.min(most, Math.max(narrowest, width)))
  const at = ({ clientX }: PointerEvent) => within(from.current!.width + from.current!.x - clientX)

  function keys(event: KeyboardEvent) {
    const to = {
      ArrowLeft: now + 24,
      ArrowRight: now - 24,
      Home: narrowest,
      End: most,
    }[event.key]
    if (to === undefined) return
    event.preventDefault()
    set(within(to))
  }
  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- one that can be moved is a control
    <div
      // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- an <hr> cannot be moved
      role="separator"
      aria-orientation="vertical"
      aria-label={m.aside_width()}
      aria-controls={id}
      aria-valuenow={now}
      aria-valuemin={narrowest}
      aria-valuemax={most}
      // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- see above
      tabIndex={0}
      className="absolute inset-y-0 -left-1.25 z-10 w-2.5 cursor-col-resize touch-none outline-none after:absolute after:inset-y-0 after:left-1 after:w-0.5 hover:after:bg-ring focus-visible:after:bg-ring active:after:bg-ring pointer-coarse:-left-2.5 pointer-coarse:w-5 pointer-coarse:after:left-2.25"
      onKeyDown={keys}
      onPointerDown={(event) => {
        if (event.button !== 0) return
        // Nothing beside it is to be selected on the way.
        event.preventDefault()
        event.currentTarget.setPointerCapture(event.pointerId)
        from.current = { x: event.clientX, width: now }
      }}
      onPointerMove={(event) => from.current && draw(at(event))}
      onPointerUp={(event) => {
        if (from.current && event.clientX !== from.current.x) set(at(event))
        from.current = undefined
      }}
      onLostPointerCapture={() => {
        from.current = undefined
        draw(undefined)
      }}
    />
  )
}

/** What there is beside a room: the files where it works and what changed there, the
 * user's terminals in that place, and what there is to say and to set about the room
 * itself. */
export function Aside({
  room,
  archived,
  people,
  agents,
  pane,
  turns,
  steps,
}: {
  room: Room
  archived: boolean
  people: Person[]
  agents: Agent[]
  pane: Pane
  /** What the coding agent did. */
  turns?: Turns
  /** Its steps, where there is or was one. */
  steps?: Of
}) {
  const { id: roomId, codingAgent: coding } = room
  const { covers, close, leave, talk } = pane
  const shown = pane.tabs && !pane.agent
  const view = useView(roomId)
  const work = useWork(room, shown)
  useAgain(room, turns)
  const hasTerminals = !!room.place?.spaceId && !archived
  function toggleTerminals() {
    if (shown && view.tab === "terminal") return close()
    pane.open("terminal")
    if (shown) look(roomId, { tab: "terminal" })
  }
  useKeys(hasTerminals, toggleTerminals)

  const bare = work.place && !work.place.repository
  const hasFiles = !!coding || !!room.place?.spaceId
  // Without a repository there are only the edits of a coding agent to show.
  const hasChanges = !!coding || !!work.place?.repository
  const tabs: [Tab, string][] = [
    ...(steps ? [["steps", m.aside_steps()] satisfies [Tab, string]] : []),
    ...(hasChanges
      ? [["changes", bare ? m.aside_edits() : m.aside_changes()] satisfies [Tab, string]]
      : []),
    ...(hasFiles ? [["files", m.aside_files()] satisfies [Tab, string]] : []),
    ...(hasTerminals ? [["terminal", m.terminal()] satisfies [Tab, string]] : []),
    ["details", m.aside_details()],
  ]
  // What one sees first is not to change under the hand: until it is known what
  // there is, nothing is chosen.
  const known = work.sight !== undefined || !!work.error
  const seen = bare || !hasChanges ? "files" : "changes"
  const first = steps ? "steps" : !hasFiles ? "details" : known ? seen : null
  const tab = tabs.some(([one]) => one === view.tab) ? view.tab! : first

  const head = "flex h-14 shrink-0 items-center gap-1 border-b px-3 max-md:px-1.5"
  // Where the step lies over the list and both over the conversation, one goes back to
  // each in its turn.
  const overList = tab === "steps" && view.front
  const back = covers && (
    <Button
      data-back
      variant="ghost"
      size="icon"
      aria-label={overList ? m.steps_back() : m.aside_back()}
      className="size-11"
      onClick={overList ? () => look(roomId, { front: false }) : close}
    >
      <ArrowLeft />
    </Button>
  )
  const toStep = (place: StepAt) => look(roomId, { ...atStep(place), tab: "steps" })
  const details = (
    <Details
      room={room}
      archived={archived}
      people={people}
      agents={agents}
      shown={shown && tab === "details"}
      toStep={toStep}
      // Where the pane covers the conversation, one goes back to that from there.
      toAgent={(place) => leave(() => pane.openAgent(place))}
    />
  )
  if (tabs.length === 1)
    return (
      <>
        <div className={head}>
          {back}
          <h2 className="ui-strong px-1.5">{m.aside_details()}</h2>
        </div>
        {details}
      </>
    )

  const on = {
    ...work,
    quote(quote: Quote) {
      // It is in the field at once, so that whatever is typed next comes below it.
      flushSync(() => addLine(`rooms/${roomId}`, quote))
      leave(() => {
        const field = talk.current?.querySelector("textarea")
        if (touch || !field) return
        field.focus({ preventScroll: true })
        field.setSelectionRange(field.value.length, field.value.length)
        field.scrollTop = field.scrollHeight
      })
    },
    toStep,
  }
  const panel = "flex min-h-0 flex-1 flex-col outline-none"
  return (
    <Tabs.Root
      value={tab}
      // Opened by hand, the changes are all there are, and not those of one turn.
      onValueChange={(to: Tab) => look(roomId, { tab: to, one: false })}
      className="flex min-h-0 flex-1 flex-col"
    >
      <div className={head}>
        {back}
        <Tabs.List aria-label={m.aside_title()} className="flex h-full min-w-0 items-stretch gap-1">
          {tabs.map(([value, name]) => (
            <Tabs.Tab
              key={value}
              value={value}
              className="ui relative px-2.5 whitespace-nowrap text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset data-active:text-foreground data-active:after:absolute data-active:after:inset-x-2.5 data-active:after:-bottom-px data-active:after:h-0.5 data-active:after:bg-primary max-md:px-3"
            >
              {name}
            </Tabs.Tab>
          ))}
        </Tabs.List>
      </div>
      {steps && (
        <Tabs.Panel value="steps" keepMounted className={panel}>
          <StepsOf
            room={roomId}
            turns={turns}
            shown={shown && tab === "steps"}
            covers={covers}
            {...steps}
          />
        </Tabs.Panel>
      )}
      <Work value={on}>
        {hasChanges && (
          <Tabs.Panel value="changes" keepMounted className={panel}>
            <Changes shown={shown && tab === "changes"} turns={turns} steps={steps} />
          </Tabs.Panel>
        )}
        {hasFiles && (
          <Tabs.Panel value="files" keepMounted className={panel}>
            <Files shown={shown && tab === "files"} />
          </Tabs.Panel>
        )}
        {hasTerminals && (
          <Tabs.Panel value="terminal" keepMounted className={panel}>
            <Terminals shown={shown && tab === "terminal"} toggle={toggleTerminals} />
          </Tabs.Panel>
        )}
      </Work>
      <Tabs.Panel value="details" keepMounted className={panel}>
        {details}
      </Tabs.Panel>
    </Tabs.Root>
  )
}

/** Has the keys for it open and shut the terminals. A shell does not use them. */
function useKeys(on: boolean, toggle: () => void) {
  const pressed = useEffectEvent((event: globalThis.KeyboardEvent) => {
    if (!isToggle(event)) return
    event.preventDefault()
    toggle()
  })
  useEffect(() => {
    if (!on) return
    window.addEventListener("keydown", pressed)
    return () => window.removeEventListener("keydown", pressed)
  }, [on])
}

/** Reads what is shown again once a turn or what an agent was at has ended, or the
 * machine is back. Not while the page is hidden: then it waits until somebody looks. */
function useAgain({ id: room, members, codingAgent: coding }: Room, turns: Turns | undefined) {
  const busy = members.some((one) => one.workingSince)
  const [rests, setRests] = useState({ busy, times: 0 })
  if (rests.busy !== busy) setRests({ busy, times: rests.times + (busy ? 0 : 1) })
  const ended = turns?.turns.findLast((t) => t.endedAt)?.id
  // What a coding agent did is not known at once.
  const sign = coding && !turns ? undefined : `${ended} ${coding?.away} ${rests.times}`
  const was = useRef(sign)
  useEffect(() => {
    was.current ??= sign
    function read() {
      if (was.current === sign || document.visibilityState === "hidden") return
      was.current = sign
      void readAgain(room)
    }
    read()
    document.addEventListener("visibilitychange", read)
    return () => document.removeEventListener("visibilitychange", read)
  }, [room, sign])
}
