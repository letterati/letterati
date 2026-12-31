import { type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt"
import { Link, useNavigate, useRouter } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft, ArrowRight } from "lucide-react"
import { memo, type ReactNode, useEffect, useMemo, useRef, useState } from "react"

import { CacheUse } from "@/cache-use"
import { Column, Columns, useColumns, walk } from "@/columns"
import { ContextText, glimpse } from "@/context-text"
import {
  cacheName,
  cacheRule,
  cacheShare,
  endName,
  fellShort,
  gap,
  modelName,
  partName,
  percent,
  tokens,
  uncached,
  useContext,
  useRequest,
  useText,
} from "@/lib/agent-contexts"
import { useModels } from "@/lib/models"
import { plain } from "@/lib/plain"
import { when } from "@/lib/when"
import { Options } from "@/options"
import { m } from "@/paraglide/messages"
import { PlaceLink } from "@/place"
import { ReadFailed } from "@/read-failed"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type ContextItem,
  type ContextLink,
  type ContextStep,
  type ContextSummary,
  type GetContextStepResponse,
  type GetContextTextRequest,
  RequestPart,
  Telling,
} from "@rpc/letterati/v1/contexts_pb"
import { CacheUse_State as State } from "@rpc/letterati/v1/timeline_pb"
import { Button, buttonVariants } from "@/ui/button"

declare module "@tanstack/react-router" {
  interface HistoryState {
    /** The page before this one is the same without the text that lies over it. */
    text?: boolean
  }
}

const ms = (at?: Timestamp) => (at ? timestampMs(at) : 0)

const link =
  "text-primary underline decoration-border underline-offset-3 wrap-anywhere hover:decoration-current max-md:-my-3 max-md:inline-block max-md:py-3"

interface Where {
  agent: Agent
  /** The context, and what the list was narrowed to. */
  id: string
  conversation?: string
}

/** What is read of a request: the place of an entry, or a part that is no entry. */
type Item = number | string

/** One context: its steps, what a model was sent in one of them, and what is in one
 * thing of that. */
export function AgentContext({
  step: wanted,
  item,
  ...where
}: Where & { step?: number; item?: Item }) {
  const { agent, id } = where
  // The providers' names are read by those who write them.
  useModels()
  const { data, error, refetch } = useContext(agent.id, id)
  // A context in use goes on, and what somebody reads is not to be taken away for that.
  const [opened, setOpened] = useState<bigint>()
  const last = data?.steps.at(-1)
  if (last && !data?.steps.some((s) => s.id === opened)) setOpened(last.id)
  if (!data?.context) return error && <ReadFailed again={refetch} />
  const { context, steps } = data
  const found = steps.find((s) => Number(s.id) === wanted)
  const step = found ?? steps.find((s) => s.id === opened) ?? last
  if (!step)
    return (
      <div className="grid content-start gap-8 lg:gap-0">
        <Head {...where} of={context} />
        <p className="ui text-muted-foreground lg:p-4.5">{m.contexts_no_steps()}</p>
      </div>
    )
  return (
    <Columns head={<Head {...where} of={context} />}>
      <Steps {...where} steps={steps} chosen={step} />
      <Request
        {...where}
        steps={steps}
        step={step}
        item={found && item}
        lost={found ? undefined : wanted}
      />
    </Columns>
  )
}

function Head({ of, ...where }: Where & { of: ContextSummary }) {
  const { agent } = where
  const { room, conversationId, began, closed, ended, previous, next, steps, cached } = of
  return (
    <header className="flex items-center justify-between gap-x-6 gap-y-3 max-md:flex-col max-md:items-start lg:min-h-12 lg:border-b lg:px-4.5 lg:py-1.5">
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-5 gap-y-0.5">
        <p className="ui-strong flex flex-wrap items-baseline gap-x-3">
          {room ? (
            <PlaceLink agentId={agent.id} id={conversationId} of={room} className={link} />
          ) : (
            <Link to="/agents/$agentId" params={{ agentId: agent.id }} className={link}>
              {m.space_log_alone({ name: agent.name })}
            </Link>
          )}
          {!closed && <span className="label text-done">{m.contexts_in_use()}</span>}
        </p>
        <p className="label flex flex-wrap gap-x-4 gap-y-0.5 text-muted-foreground tabular-nums">
          <span>{m.contexts_began({ time: when(ms(began)) })}</span>
          {closed && (
            <span>{m.contexts_over({ time: when(ms(closed)), why: endName(ended) })}</span>
          )}
          {previous && (
            <span>
              {m.contexts_previous()}
              <To {...where} id={previous.id} className={link}>
                #{previous.number}
              </To>
              {m.contexts_previous_why({ why: endName(previous.ended) })}
            </span>
          )}
          <span>{m.turn_steps({ count: steps })}</span>
          <span>
            {m.contexts_cache_rate({ share: cached === undefined ? "—" : percent(cached) })}
          </span>
        </p>
      </div>
      <div className="flex shrink-0 gap-2">
        <Beside {...where} to={previous} />
        <Beside {...where} to={next} after />
      </div>
    </header>
  )
}

function To({
  agent,
  id,
  conversation,
  step,
  ...rest
}: Where & {
  step?: bigint
  className?: string
  "aria-label"?: string
  "aria-current"?: boolean
  children: ReactNode
}) {
  return (
    <Link
      to="/admin/agents/$agentId/contexts/$contextId"
      params={{ agentId: agent.id, contextId: id }}
      search={{ ...(conversation && { conversation }), ...(step && { step: Number(step) }) }}
      // Another step is another look at the same page.
      replace={!!step}
      resetScroll={!step}
      {...rest}
    />
  )
}

/** The way to the context before or after this one. */
function Beside({ to, after, ...where }: Where & { to?: ContextLink; after?: boolean }) {
  const Arrow = after ? ArrowRight : ArrowLeft
  if (!to)
    return (
      <Button
        variant="outline"
        size="icon"
        className="max-md:size-11"
        disabled
        aria-label={after ? m.contexts_no_next() : m.contexts_no_previous()}
      >
        <Arrow />
      </Button>
    )
  return (
    <To
      {...where}
      id={to.id}
      aria-label={(after ? m.contexts_to_next : m.contexts_to_previous)({ number: to.number })}
      className={cn(buttonVariants({ variant: "outline" }), "tabular-nums max-md:h-11")}
    >
      {!after && <Arrow />}#{to.number}
      {after && <Arrow />}
    </To>
  )
}

/** Brings a line of a column into sight, and moves nothing but that column. */
function center(box: HTMLElement | null | undefined, one?: HTMLElement | null) {
  if (!box || !one) return
  const { top, height } = one.getBoundingClientRect()
  const { top: from, height: room } = box.getBoundingClientRect()
  box.scrollTop += top - from - (room - height) / 2
}

const row =
  "relative flex h-9 w-full items-center text-left tabular-nums outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset pointer-coarse:h-11"
const lit = (chosen: boolean) => (chosen ? "bg-sidebar-accent" : "hover:bg-muted")

/** The steps, the latest first, so that one sees which of them took much. */
function Steps({ steps, chosen, ...where }: Where & { steps: ContextStep[]; chosen: ContextStep }) {
  const [missed, setMissed] = useState(false)
  const columns = useColumns()
  const list = useRef<HTMLDivElement>(null)
  const shown = useMemo(
    () => steps.filter((s) => !missed || fellShort(s.model?.cache)).toReversed(),
    [steps, missed],
  )
  const most = useMemo(
    () => Math.max(1, ...steps.map((s) => Number(s.model?.inputTokens ?? 0n))),
    [steps],
  )
  // Once, for the one that the page was opened at. Those one goes on to are in sight.
  useEffect(() => {
    center(list.current?.parentElement, list.current?.querySelector<HTMLElement>("[aria-current]"))
  }, [])
  const { agent, id, conversation } = where
  return (
    <Column
      place={1}
      label={m.contexts_steps_title()}
      className="max-lg:max-h-80 max-lg:overflow-y-auto max-lg:border max-lg:bg-card"
      onKeyDown={(event) => walk(event, columns > 1)}
      head={
        <div className="grid gap-2 max-lg:pb-3 lg:px-4.5 lg:pt-3 lg:pb-1.5">
          <h2 className="ui-strong max-lg:block lg:sr-only">{m.contexts_steps_title()}</h2>
          <Options
            label={m.contexts_step_cache()}
            value={missed ? "missed" : "all"}
            options={[
              ["all", m.contexts_all_steps()],
              ["missed", m.contexts_missed_steps()],
            ]}
            onChange={(to) => setMissed(to === "missed")}
          />
          <p aria-hidden className="caption flex text-muted-foreground max-lg:px-4.5">
            <span className={cells.step}>{m.contexts_step()}</span>
            <span className="flex-1" />
            <span className={cells.input}>{m.contexts_step_input()}</span>
            <span className={cells.share}>{m.contexts_step_share()}</span>
          </p>
        </div>
      }
    >
      {shown.length === 0 ? (
        <p className="ui px-4.5 py-3 text-muted-foreground">{m.contexts_none_missed()}</p>
      ) : (
        <div ref={list}>
          {shown.map((s) => (
            <OneStep
              key={s.id}
              agent={agent}
              id={id}
              conversation={conversation}
              of={s}
              most={most}
              chosen={s === chosen}
            />
          ))}
        </div>
      )}
    </Column>
  )
}

const cells = {
  step: "w-13 shrink-0",
  input: "w-13 shrink-0 text-right",
  share: "w-15 shrink-0 text-right",
}

/** What was sent is as long as its bar, and what had to be read anew stands out in it. */
const OneStep = memo(function OneStep({
  of: { id: step, model, summary },
  most,
  chosen,
  ...where
}: Where & { of: ContextStep; most: number; chosen: boolean }) {
  if (!model) return null
  const input = Number(model.inputTokens ?? 0n)
  const fresh = Number(uncached(model) ?? 0n) + Number(model.writtenTokens ?? 0n)
  return (
    <To
      {...where}
      data-line={String(step)}
      step={step}
      aria-current={chosen || undefined}
      aria-label={[
        m.contexts_step_line({
          step: String(step),
          count: tokens(model.inputTokens),
          cache: cacheName(model, true),
        }),
        ...(summary ? [m.contexts_step_summary()] : []),
      ].join(m.list_separator())}
      className={cn("ui px-4.5", row, lit(chosen))}
    >
      <span className={cells.step}>{String(step)}</span>
      <span className="flex h-1.5 min-w-0 flex-1">
        <span className={seen.read} style={{ width: percent(Math.max(input - fresh, 0) / most) }} />
        <span className={seen.fresh} style={{ width: percent(fresh / most) }} />
      </span>
      <span className={cells.input}>{tokens(model.inputTokens)}</span>
      <span
        title={cacheName(model, true)}
        className={cn(
          "label",
          cells.share,
          fellShort(model.cache) ? "text-caution" : "text-muted-foreground",
        )}
      >
        {summary ? m.contexts_step_summary() : cacheShare(model)}
      </span>
    </To>
  )
})

/** Of the input of a step: what came out of the cache, and what did not. */
const seen = { read: "bg-muted-foreground/40", fresh: "bg-primary" }

/** What stays the same is grey, and what a conversation adds is blue. */
const grounds: Partial<Record<RequestPart, string>> = {
  [RequestPart.SYSTEM]: "bg-muted-foreground/90",
  [RequestPart.TOOLS]: "bg-muted-foreground/72",
  [RequestPart.ROOM]: "bg-muted-foreground/58",
  [RequestPart.SKILLS]: "bg-muted-foreground/45",
  [RequestPart.MEMORY]: "bg-muted-foreground/32",
  [RequestPart.HEARD]: "bg-primary",
  [RequestPart.STEP]: "bg-primary/80",
  [RequestPart.RESULT]: "bg-primary/62",
  [RequestPart.SUMMARY]: "bg-primary/45",
  [RequestPart.NOTE]: "bg-primary/28",
  [RequestPart.NOW]: "bg-muted-foreground/18",
}

/** One thing in a request, whether it is an entry of the context or stands around them. */
interface Line {
  item: Item
  part: RequestPart
  entry?: ContextItem
  /** All of its text, where that is here already. */
  text?: string
  what?: GetContextTextRequest["what"]
}

/** The order in which a model reads it: what stays the same, the entries, and the note at
 * the end. */
function linesOf({ head, items, now }: GetContextStepResponse): Line[] {
  const all: Line[] = head.map((part) => ({
    item: RequestPart[part].toLowerCase(),
    part,
    what: { case: "head", value: part },
  }))
  for (const entry of items) {
    const { part, position, text } = entry
    all.push({
      item: position,
      part,
      entry,
      // Of a short one all is there.
      text: text?.length ? undefined : (text?.text ?? ""),
      what: { case: "position", value: position },
    })
  }
  if (now)
    all.push({
      item: RequestPart[RequestPart.NOW].toLowerCase(),
      part: RequestPart.NOW,
      text: now,
    })
  return all
}

/** What the step was given that the one before it had not, and rather what the agent heard
 * or got back than what it had written itself. */
function newest(lines: Line[], before: number) {
  const entries = lines.filter((l) => l.entry)
  const fresh = entries.filter((l) => l.entry!.position > before)
  return fresh.find((l) => l.part !== RequestPart.STEP) ?? fresh[0] ?? entries.at(-1) ?? lines[0]
}

/** The request of a step: what it took, what it was made of, and all that is in it. */
function Request({
  steps,
  step,
  item,
  lost,
  ...where
}: Where & {
  steps: ContextStep[]
  step: ContextStep
  item?: Item
  /** The step that was asked for, and is not in this context. */
  lost?: number
}) {
  const { agent, id, conversation } = where
  const columns = useColumns()
  const navigate = useNavigate()
  const router = useRouter()
  const [kind, setKind] = useState<RequestPart>()
  const [raw, setRaw] = useState(false)
  const { data, error, refetch } = useRequest(agent.id, id, step.id)
  // Until the request of another step is there, that of the one before stays, faint.
  const there = data?.step === step.id
  const sent = error && !there ? undefined : data?.sent
  const of = there ? step : steps.find((s) => s.id === data?.step)
  const all = useMemo(() => (sent ? linesOf(sent) : []), [sent])
  const only = kind !== undefined && all.some((l) => l.part === kind) ? kind : undefined
  const lines = useMemo(
    () => (only === undefined ? all : all.filter((l) => l.part === only)),
    [all, only],
  )
  const asked = lines.find((l) => l.item === item)
  const chosen = asked ?? (columns === 3 && sent ? newest(lines, sent.before) : undefined)

  const list = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!there || columns === 1) return
    const box = list.current?.parentElement
    center(box, list.current?.querySelector<HTMLElement>("[aria-current], [data-bound]"))
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- it goes by which request is there and which part of it, and not by what is chosen in that
  }, [there, step.id, only, columns])

  const now = useRef({ step, columns })
  useEffect(() => {
    now.current = { step, columns }
  })
  // It stays the same, so that of hundreds of lines only two are drawn anew.
  const read = useMemo(
    () => (to?: Item) =>
      void navigate({
        to: "/admin/agents/$agentId/contexts/$contextId",
        params: { agentId: agent.id, contextId: id },
        search: {
          ...(conversation && { conversation }),
          step: Number(now.current.step.id),
          ...(to !== undefined && { item: to }),
        },
        // Over the list it is a page to go back from.
        replace: now.current.columns !== 2 || to === undefined,
        state: { text: now.current.columns === 2 && to !== undefined },
        resetScroll: false,
      }),
    [navigate, agent.id, id, conversation],
  )
  const close = () => (router.state.location.state.text ? router.history.back() : read())
  const covered = columns === 2 && !!chosen
  const from = useRef<Item>(undefined)
  useEffect(() => {
    if (covered) from.current = chosen.item
    // Whoever comes back from a text goes on at the line that led to it.
    else if (from.current !== undefined) {
      if (document.activeElement === document.body)
        list.current
          ?.querySelector<HTMLElement>(`[data-line="${from.current}"]`)
          ?.focus({ preventScroll: true })
      from.current = undefined
    }
  }, [covered, chosen?.item])
  const faint = cn(!there && !error && "opacity-50 transition-opacity delay-200")
  const text = chosen && data && (
    <div className={faint}>
      <Read
        key={`${data.step} ${chosen.item}`}
        agentId={agent.id}
        contextId={id}
        step={data.step}
        of={chosen}
        raw={raw}
      />
    </div>
  )
  const about = chosen && (
    <About agentId={agent.id} of={chosen} raw={raw} setRaw={setRaw} inline={columns === 1}>
      {columns === 2 && <Back close={close} />}
    </About>
  )
  return (
    <>
      <Column
        place={2}
        label={m.contexts_request({ step: String(step.id) })}
        className="max-lg:border max-lg:bg-card"
        inert={covered}
        aria-busy={!there && !error}
        onKeyDown={(event) => walk(event, columns === 3)}
        head={
          <Made
            agentId={agent.id}
            step={step}
            lost={lost}
            sent={sent}
            kind={only}
            choose={(to) => {
              setKind(to === only ? undefined : to)
              // The address names what one reads, so not what is no longer in the list.
              if (to !== only && asked && asked.part !== to) read()
            }}
          />
        }
      >
        <div ref={list} className={faint}>
          {error && !there && (
            <div className="px-4.5 py-3">
              <ReadFailed again={refetch} />
            </div>
          )}
          {sent && of && (
            <Lines
              lines={lines}
              before={sent.before}
              step={of}
              chosen={chosen?.item}
              opens={columns === 1}
              inline={
                columns === 1 && (
                  <>
                    {about}
                    {text}
                  </>
                )
              }
              read={read}
            />
          )}
          {sent && (
            <p className="remark border-t px-4.5 py-3 text-pretty text-muted-foreground">
              {told(sent.telling)}
            </p>
          )}
        </div>
      </Column>
      {columns > 1 && chosen && data && (
        <Column
          // Each text is read from its beginning.
          key={`${data.step} ${chosen.item}`}
          place={3}
          label={m.contexts_text()}
          head={about}
          onKeyDown={(event) => {
            if (columns === 2 && event.key === "Escape") close()
          }}
        >
          {text}
        </Column>
      )}
    </>
  )
}

function Back({ close }: { close(): void }) {
  const button = useRef<HTMLButtonElement>(null)
  useEffect(() => button.current?.focus({ preventScroll: true }), [])
  return (
    <Button
      ref={button}
      variant="ghost"
      size="icon"
      aria-label={m.contexts_text_back()}
      className="-ml-2 pointer-coarse:size-11"
      onClick={() => close()}
    >
      <ArrowLeft />
    </Button>
  )
}

const told = (telling: Telling) =>
  telling === Telling.SAME
    ? m.contexts_told_same()
    : telling === Telling.OTHER
      ? m.contexts_told_other()
      : m.contexts_told_unknown()

/** What the step took, and what its request was made of. Of these parts one may be chosen,
 * and then the list has nothing else. */
function Made({
  agentId,
  step: { id: step, at, model, sinceMs },
  lost,
  sent,
  kind,
  choose,
}: {
  agentId: string
  step: ContextStep
  lost?: number
  sent?: GetContextStepResponse
  kind?: RequestPart
  choose(kind: RequestPart): void
}) {
  const parts = sent?.parts ?? []
  const figures: [name: string, value: string, look?: string][] = model
    ? [
        [m.contexts_step_input(), tokens(model.inputTokens)],
        [m.contexts_step_read(), tokens(model.cachedTokens), seen.read],
        [m.contexts_step_written(), tokens(model.writtenTokens), seen.fresh],
        [m.contexts_step_uncached(), tokens(uncached(model)), seen.fresh],
        [m.contexts_step_output(), tokens(model.outputTokens)],
      ]
    : []
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3.5 max-lg:pb-3.5 lg:px-4.5 lg:py-3.5">
      {lost && <p className="ui text-muted-foreground">{m.contexts_other_step({ step: lost })}</p>}
      <div className="grid gap-0.5">
        <div className="flex flex-wrap items-baseline justify-between gap-x-4">
          <h2 className="ui-strong">{m.contexts_request({ step: String(step) })}</h2>
          <Link
            to="/admin/agents/$agentId/timeline"
            params={{ agentId }}
            search={{ step: Number(step) }}
            className={cn("label", link)}
          >
            {m.contexts_in_timeline()}
          </Link>
        </div>
        {model && (
          <p className="label flex flex-wrap gap-x-3 text-muted-foreground tabular-nums">
            <span className="wrap-anywhere">{modelName(model.provider, model.model)}</span>
            <span>{when(ms(at))}</span>
            {sinceMs > 0 && <span>{m.contexts_step_since({ time: gap(Number(sinceMs)) })}</span>}
            <CacheUse of={model} sinceMs={Number(sinceMs)} alone />
          </p>
        )}
      </div>
      <dl className="flex flex-wrap gap-x-5 gap-y-2 tabular-nums">
        {figures.map(([name, value, look]) => (
          <div key={name}>
            <dt className="caption flex items-center gap-1.5 text-muted-foreground">
              {look && <span aria-hidden className={cn("size-2 shrink-0", look)} />}
              {name}
            </dt>
            <dd className="ui">{value}</dd>
          </div>
        ))}
      </dl>
      {parts.length > 0 && (
        <div className="grid gap-1.5">
          <h3 className="caption text-muted-foreground">{m.contexts_parts()}</h3>
          {/* The provider counts only the whole, so that the parts are estimates: good
              enough to see which is long, and no figures to show. */}
          <div aria-hidden className="flex h-4 gap-px">
            {parts.map((p) => (
              <button
                key={p.part}
                type="button"
                tabIndex={-1}
                aria-label={partName(p.part)}
                title={partName(p.part)}
                className={cn(
                  "min-w-0.5 cursor-pointer basis-0 transition-opacity duration-160",
                  grounds[p.part],
                  kind !== undefined && kind !== p.part && "opacity-30",
                )}
                style={{ flexGrow: Number(p.tokens) }}
                onClick={() => choose(p.part)}
              />
            ))}
          </div>
          <ul aria-label={m.contexts_parts()} className="-mx-1.5 flex flex-wrap">
            {parts.map((p) => (
              <li key={p.part}>
                <button
                  type="button"
                  aria-pressed={kind === p.part}
                  onClick={() => choose(p.part)}
                  className="caption flex h-6.5 items-center gap-1.5 px-1.5 text-muted-foreground outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring aria-pressed:bg-accent aria-pressed:text-accent-foreground pointer-coarse:h-11"
                >
                  <span aria-hidden className={cn("size-2.5 shrink-0", grounds[p.part])} />
                  {partName(p.part)}
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}

const Lines = memo(function Lines({
  lines,
  before,
  step,
  chosen,
  opens,
  inline,
  read,
}: {
  lines: Line[]
  before: number
  step: ContextStep
  chosen?: Item
  /** What is in the chosen one stands below it, as there is no column for it. */
  opens: boolean
  inline: ReactNode
  read(item?: Item): void
}) {
  const first = step.model?.cache?.state === State.FIRST
  // Before the first that the step before had not, or behind them all.
  const at = lines.findIndex(
    ({ entry, part }) => (entry && entry.position > before) || part === RequestPart.NOW,
  )
  const bound = first ? (
    <p className="remark px-4.5 py-2 text-muted-foreground">{m.contexts_first_step()}</p>
  ) : (
    <Bound step={step} position={before} />
  )
  return (
    <>
      {lines.map((one, i) => (
        <div key={one.item} className={cn(i > 0 && (i !== at || first) && "border-t")}>
          {i === at && <div className="border-b">{bound}</div>}
          <OneLine of={one} chosen={one.item === chosen} opens={opens} read={read} />
          {one.item === chosen && inline}
        </div>
      ))}
      {at < 0 && bound}
    </>
  )
})

const OneLine = memo(function OneLine({
  of: { item, part, entry },
  chosen,
  opens,
  read,
}: {
  of: Line
  chosen: boolean
  /** It opens where it is, and shuts again. */
  opens: boolean
  read(item?: Item): void
}) {
  return (
    <button
      type="button"
      data-line={item}
      aria-current={chosen || undefined}
      aria-expanded={opens ? chosen : undefined}
      onClick={() => read(chosen && opens ? undefined : item)}
      className={cn("ui gap-2.5 px-4.5", row, lit(chosen))}
    >
      <span className="label w-7 shrink-0 text-muted-foreground">{entry?.position}</span>
      <span aria-hidden className={cn("size-2.5 shrink-0", grounds[part])} />
      <span className="shrink-0">{partName(part)}</span>
      <span className="min-w-0 flex-1 truncate text-muted-foreground">
        {entry?.text && glimpse(part, entry)}
      </span>
      {entry && (entry.empty || entry.short) && (
        <span className={cn("label shrink-0", entry.short && "text-caution")}>
          {entry.empty ? m.contexts_item_empty() : m.contexts_item_short()}
        </span>
      )}
    </button>
  )
})

/** Where the request of the step before ended. */
function Bound({ step: { model, sinceMs }, position }: { step: ContextStep; position: number }) {
  if (!model) return null
  const state = model.cache?.state
  const rule = cacheRule(model, Number(sinceMs))
  const words =
    state === State.HIT
      ? m.contexts_bound_hit
      : state === State.PARTIAL
        ? m.contexts_bound_partial
        : state === State.MISS
          ? m.contexts_bound_miss
          : m.contexts_bound_unknown
  return (
    <p
      data-bound
      className={cn(
        "remark border-t-2 border-dashed px-4.5 py-2 text-pretty",
        state === State.HIT
          ? "border-done text-done"
          : fellShort(model.cache)
            ? "border-caution text-caution"
            : "text-muted-foreground",
      )}
    >
      {words({ position, rule })}
    </p>
  )
}

/** What is to be said of a text besides itself. */
function About({
  agentId,
  of: { part, entry },
  raw,
  setRaw,
  inline,
  children,
}: {
  agentId: string
  of: Line
  /** It is shown as it came, and not taken apart. */
  raw: boolean
  setRaw(raw: boolean): void
  /** It stands below the line that says what it is. */
  inline: boolean
  children?: ReactNode
}) {
  return (
    <div className={cn("flex items-center gap-2 px-4.5", inline ? "pt-3" : "min-h-13 py-2")}>
      {children}
      <div className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-4 gap-y-0.5">
        {!inline && (
          <h2 className="ui-strong">
            {entry && `${m.contexts_item({ position: entry.position })} · `}
            {partName(part)}
          </h2>
        )}
        <p className="label flex flex-wrap gap-x-3 text-muted-foreground tabular-nums">
          <Kept of={entry} />
        </p>
      </div>
      <Button
        variant="ghost"
        aria-pressed={raw}
        className="shrink-0 px-2 aria-pressed:bg-accent aria-pressed:text-accent-foreground max-md:h-11 pointer-coarse:h-11"
        onClick={() => setRaw(!raw)}
      >
        {m.contexts_text_raw()}
      </Button>
      {!!entry?.id && (
        <Link
          to="/admin/agents/$agentId/timeline"
          params={{ agentId }}
          search={{ step: Number(entry.id) }}
          aria-label={m.contexts_item_link({ position: entry.position })}
          className={cn("label shrink-0", link)}
        >
          {m.contexts_in_timeline()}
        </Link>
      )}
    </div>
  )
}

/** Whether the model was sent all of an entry, and what went with it. */
function Kept({ of: entry }: { of?: ContextItem }) {
  if (!entry) return <span>{m.contexts_fixed()}</span>
  const { empty, short, reasoning, pictures } = entry
  return (
    <>
      <span className={cn(short && "text-caution")}>
        {empty
          ? m.contexts_item_empty()
          : short
            ? m.contexts_item_short()
            : m.contexts_item_whole()}
      </span>
      {reasoning && <span>{m.contexts_item_reasoning()}</span>}
      {pictures.length > 0 && (
        <span className="wrap-anywhere">
          {m.contexts_item_picture_names({
            names: pictures.map(plain).join(m.list_separator()),
          })}
        </span>
      )}
    </>
  )
}

/** One text, which is asked for once somebody wants to read it: all of them together may
 * have hundreds of thousands of characters. */
function Read({
  agentId,
  contextId,
  step,
  of: { part, text: all, what, entry },
  raw,
}: {
  agentId: string
  contextId: string
  step: bigint
  of: Line
  raw: boolean
}) {
  const wanted = all === undefined
  const { data, error } = useText(agentId, contextId, step, what ?? { case: undefined }, wanted)
  const text = all ?? data
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-4.5 py-3.5">
      {text !== undefined &&
        (text ? (
          <ContextText part={part} text={text} calls={entry?.calls ?? 0} raw={raw} />
        ) : (
          <p className="ui text-muted-foreground">{m.timeline_blank()}</p>
        ))}
      {error && <p className="ui text-stuck">{m.timeline_whole_failed()}</p>}
    </div>
  )
}
