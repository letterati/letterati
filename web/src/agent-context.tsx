import { type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft, ArrowRight, ChevronRight, History } from "lucide-react"
import { memo, type ReactNode, useState } from "react"

import { cell, wide } from "@/agent-contexts"
import { CacheUse } from "@/cache-use"
import { Block } from "@/code"
import { Facts } from "@/facts"
import {
  cacheRule,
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
import { brief, headed } from "@/lib/head"
import { plain } from "@/lib/plain"
import { when } from "@/lib/when"
import { Options } from "@/options"
import { Card, Part, pressable } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { PlaceLink } from "@/place"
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

const ms = (at?: Timestamp) => (at ? timestampMs(at) : 0)

const link =
  "text-primary underline decoration-border underline-offset-3 wrap-anywhere hover:decoration-current max-md:-my-3 max-md:inline-block max-md:py-3"

interface Where {
  agent: Agent
  /** The context, and what the list was narrowed to. */
  id: string
  conversation?: string
}

/** One context: what each step in it took, and what a model was sent in one of them. */
export function AgentContext({ step: wanted, ...where }: Where & { step?: number }) {
  const { agent, id } = where
  // The providers' names are read by those who write them.
  useModels()
  const { data, error, refetch } = useContext(agent.id, id)
  if (!data?.context) return error && <ReadFailed again={refetch} />
  const { context, steps } = data
  const found = steps.find((s) => Number(s.id) === wanted)
  const step = found ?? steps.at(-1)
  return (
    <>
      <Head {...where} of={context} />
      {!step ? (
        <p className="ui text-muted-foreground">{m.contexts_no_steps()}</p>
      ) : (
        <>
          {wanted && !found && (
            <p className="ui text-muted-foreground">{m.contexts_other_step({ step: wanted })}</p>
          )}
          <Request {...where} step={step}>
            <Steps {...where} steps={steps} chosen={step} />
          </Request>
        </>
      )}
    </>
  )
}

function Head({ of, ...where }: Where & { of: ContextSummary }) {
  const { agent } = where
  const { room, conversationId, began, closed, ended, previous, next, steps, cached } = of
  return (
    <header className="flex items-start justify-between gap-x-6 gap-y-3 max-md:flex-col">
      <div className="grid min-w-0 gap-1">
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
        <p className="label flex flex-wrap gap-x-3 gap-y-0.5 text-muted-foreground tabular-nums">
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
      <nav className="flex shrink-0 gap-2">
        <Beside {...where} to={previous} />
        <Beside {...where} to={next} after />
      </nav>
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

/** The request of a step, read once for what it is made of and for what is in it. The
 * steps stand between the two. */
function Request({ step, children, ...where }: Where & { step: ContextStep; children: ReactNode }) {
  const { data, error, refetch } = useRequest(where.agent.id, where.id, step.id)
  const failed = error && !data && <ReadFailed again={refetch} />
  const number = String(step.id)
  return (
    <>
      <Part title={m.contexts_parts()}>
        <p className="remark -mt-2 text-pretty text-muted-foreground">
          {(step.model?.inputTokens === undefined
            ? m.contexts_parts_note_raw
            : m.contexts_parts_note)({ step: number })}
        </p>
        {failed}
        {/* It keeps its height, so that the table below stays where one presses. */}
        <div className="min-h-24">{data && <Parts step={step} of={data} />}</div>
      </Part>
      {children}
      <Part title={m.contexts_request({ step: number })}>
        {failed}
        {data && (
          <>
            <p className="remark -mt-2 text-pretty text-muted-foreground">
              {told(data.telling)}{" "}
              <Link
                to="/admin/agents/$agentId/timeline"
                params={{ agentId: where.agent.id }}
                search={{ step: Number(step.id) }}
                className={link}
              >
                {m.contexts_in_timeline()}
              </Link>
            </p>
            <Sent key={number} {...where} step={step} of={data} />
          </>
        )}
      </Part>
    </>
  )
}

const told = (telling: Telling) =>
  telling === Telling.SAME
    ? m.contexts_told_same()
    : telling === Telling.OTHER
      ? m.contexts_told_other()
      : m.contexts_told_unknown()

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

function Parts({
  step: { model },
  of: { parts },
}: {
  step: ContextStep
  of: GetContextStepResponse
}) {
  const total = parts.reduce((sum, p) => sum + Number(p.tokens), 0)
  return (
    <div className="grid gap-2.5">
      <div aria-hidden className="flex h-4 gap-px">
        {parts.map((p) => (
          <div
            key={p.part}
            title={`${partName(p.part)} · ${tokens(p.tokens)} · ${percent(Number(p.tokens) / total)}`}
            className={cn("min-w-0.5 basis-0", grounds[p.part])}
            style={{ flexGrow: Number(p.tokens) }}
          />
        ))}
      </div>
      <ul className="label flex flex-wrap gap-x-4 gap-y-1 tabular-nums">
        {parts.map((p) => (
          <li key={p.part} className="flex items-center gap-1.5">
            <span aria-hidden className={cn("size-2.5 shrink-0", grounds[p.part])} />
            <span className="text-muted-foreground">{partName(p.part)}</span>
            {tokens(p.tokens)}
          </li>
        ))}
      </ul>
      {model && (
        <p className="ui tabular-nums">
          {m.contexts_total({
            count: tokens(model.inputTokens),
            model: modelName(model.provider, model.model),
          })}
        </p>
      )}
    </div>
  )
}

function Steps({ steps, chosen, ...where }: Where & { steps: ContextStep[]; chosen: ContextStep }) {
  const [missed, setMissed] = useState(false)
  const shown = missed ? steps.filter((s) => fellShort(s.model?.cache)) : steps
  const right = cn(cell, "text-right font-normal")
  return (
    <Part title={m.contexts_steps_title()}>
      <Options
        label={m.contexts_step_cache()}
        value={missed ? "missed" : "all"}
        options={[
          ["all", m.contexts_all_steps()],
          ["missed", m.contexts_missed_steps()],
        ]}
        onChange={(to) => setMissed(to === "missed")}
      />
      {shown.length === 0 ? (
        <p className="ui text-muted-foreground">{m.contexts_none_missed()}</p>
      ) : (
        <Card>
          {/* A context may have hundreds of steps, and what they are for stands below. */}
          <div className="max-h-112 overflow-y-auto">
            <table className="ui w-full border-collapse tabular-nums">
              <thead className="label sticky top-0 z-10 bg-card text-left text-muted-foreground shadow-[0_1px_var(--lt-rule)]">
                <tr>
                  <th className={cn(cell, "pl-4.5 font-normal")}>{m.contexts_step()}</th>
                  <th className={right}>{m.contexts_step_input()}</th>
                  <th className={cn(right, wide)}>{m.contexts_step_read()}</th>
                  <th className={cn(right, wide)}>{m.contexts_step_written()}</th>
                  <th className={cn(right, wide)}>{m.contexts_step_uncached()}</th>
                  <th className={cn(right, wide)}>{m.contexts_step_output()}</th>
                  <th className={cn(right, wide)}>{m.contexts_step_gap()}</th>
                  <th className={cn(cell, "font-normal")}>{m.contexts_step_cache()}</th>
                  <th className={cn(cell, "w-0 pr-3")}>
                    <span className="sr-only">{m.contexts_in_timeline()}</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {shown.map((s) => (
                  <Row key={s.id} {...where} of={s} first={s === steps[0]} chosen={s === chosen} />
                ))}
              </tbody>
            </table>
          </div>
        </Card>
      )}
    </Part>
  )
}

function Row({
  of: { id: step, model, sinceMs, summary },
  first,
  chosen,
  ...where
}: Where & { of: ContextStep; first: boolean; chosen: boolean }) {
  if (!model) return null
  const right = cn(cell, "text-right")
  return (
    <tr
      className={cn("relative border-t first:border-t-0", chosen ? "bg-accent" : "hover:bg-muted")}
    >
      <td className={cn(cell, "pl-4.5")}>
        <To
          {...where}
          step={step}
          aria-current={chosen}
          className="outline-none after:absolute after:inset-0 focus-visible:after:ring-2 focus-visible:after:ring-ring focus-visible:after:ring-inset"
        >
          {String(step)}
        </To>
        {summary && (
          <span className="label ml-2 text-muted-foreground">{m.contexts_step_summary()}</span>
        )}
        <span className="label block text-muted-foreground md:hidden">
          {m.contexts_step_uncached_of({ count: tokens(uncached(model)) })}
        </span>
      </td>
      <td className={right}>{tokens(model.inputTokens)}</td>
      <td className={cn(right, wide)}>{tokens(model.cachedTokens)}</td>
      <td className={cn(right, wide)}>{tokens(model.writtenTokens)}</td>
      <td className={cn(right, wide)}>{tokens(uncached(model))}</td>
      <td className={cn(right, wide)}>{tokens(model.outputTokens)}</td>
      <td className={cn(right, wide, "text-muted-foreground")}>
        {first ? "—" : gap(Number(sinceMs))}
      </td>
      <td className={cell}>
        <CacheUse of={model} sinceMs={Number(sinceMs)} />
      </td>
      <td className="pr-3 align-middle max-md:pr-1">
        <Link
          to="/admin/agents/$agentId/timeline"
          params={{ agentId: where.agent.id }}
          search={{ step: Number(step) }}
          title={m.contexts_in_timeline()}
          aria-label={m.contexts_step_link({ step: String(step) })}
          className={cn(
            buttonVariants({ variant: "ghost", size: "icon-sm" }),
            "relative text-muted-foreground max-md:size-11",
          )}
        >
          <History />
        </Link>
      </td>
    </tr>
  )
}

function Sent({
  step,
  of: { parts, head, items, before, now },
  ...where
}: Where & { step: ContextStep; of: GetContextStepResponse }) {
  const { agent, id } = where
  const state = step.model?.cache?.state
  const text = { agentId: agent.id, contextId: id, step: step.id }
  const bound = state !== State.FIRST && <Bound step={step} position={before} />
  return (
    <Card>
      {head.map((part) => (
        <Opens
          key={part}
          label={partName(part)}
          note={m.contexts_fixed()}
          size={parts.find((p) => p.part === part)?.tokens}
          text={text}
          what={{ case: "head", value: part }}
          language={part === RequestPart.TOOLS ? "json" : undefined}
        />
      ))}
      {state === State.FIRST && (
        <p className="label border-t px-4.5 py-2 text-muted-foreground">
          {m.contexts_first_step()}
        </p>
      )}
      {before === 0 && bound}
      <Items agentId={agent.id} text={text} items={items.slice(0, before)} />
      {before > 0 && bound}
      <Items agentId={agent.id} text={text} items={items.slice(before)} />
      {now && (
        <div className="border-t px-4.5 py-2.5">
          <Block title={partName(RequestPart.NOW)} code={now} />
        </div>
      )}
    </Card>
  )
}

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

type Text = Pick<GetContextTextRequest, "agentId" | "contextId" | "step">

const Items = memo(function Items({
  agentId,
  text,
  items,
}: {
  agentId: string
  text: Text
  items: ContextItem[]
}) {
  return items.map((it) => (
    <Opens
      key={it.position}
      label={partName(it.part)}
      note={m.contexts_item({ position: it.position })}
      text={text}
      what={{ case: "position", value: it.position }}
      begins={it.text}
      end={
        <>
          {it.reasoning && <span className="max-md:hidden">{m.contexts_item_reasoning()}</span>}
          {it.pictures.length > 0 && (
            <span>{m.contexts_item_pictures({ count: it.pictures.length })}</span>
          )}
          <span className={cn(it.short && "text-caution")}>
            {it.empty
              ? m.contexts_item_empty()
              : it.short
                ? m.contexts_item_short()
                : m.contexts_item_whole()}
          </span>
        </>
      }
      more={
        it.pictures.length > 0 && (
          <p className="label wrap-anywhere text-muted-foreground">
            {m.contexts_item_picture_names({
              names: it.pictures.map(plain).join(m.list_separator()),
            })}
          </p>
        )
      }
      beside={
        it.id === 0n ? (
          // The others have a link here, and what stands before it is in one column.
          <span className="w-10 shrink-0 max-md:w-12" />
        ) : (
          <Link
            to="/admin/agents/$agentId/timeline"
            params={{ agentId }}
            search={{ step: Number(it.id) }}
            title={m.contexts_in_timeline()}
            aria-label={m.contexts_item_link({ position: it.position })}
            className={cn(
              buttonVariants({ variant: "ghost", size: "icon-sm" }),
              "mr-3 shrink-0 text-muted-foreground max-md:mr-1 max-md:size-11",
            )}
          >
            <History />
          </Link>
        )
      }
    />
  ))
})

/** A line for each text, which is asked for once somebody opens it: all of them together
 * may have hundreds of thousands of characters. */
function Opens({
  label,
  note,
  size,
  begins,
  end,
  more,
  beside,
  text: { agentId, contextId, step },
  what,
  language,
}: {
  label: string
  note: string
  size?: bigint
  begins?: ContextItem["text"]
  end?: ReactNode
  more?: ReactNode
  beside?: ReactNode
  text: Text
  what: GetContextTextRequest["what"]
  language?: string
}) {
  const [open, setOpen] = useState(false)
  // Of a short one all is there.
  const all = begins && begins.length === 0 ? begins.text : undefined
  const { data, error } = useText(agentId, contextId, step, what, open && all === undefined)
  const text = all ?? data
  const { head, told: facts, words } = headed(text ?? "")
  return (
    <div className="border-t [contain-intrinsic-size:auto_2.25rem] max-md:[contain-intrinsic-size:auto_3.5rem] [content-visibility:auto] first:border-t-0">
      <div className="flex items-center">
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          className={cn(
            pressable,
            "ui flex min-h-9 min-w-0 flex-1 items-center gap-2 py-1.5 pr-3 pl-4.5 text-left max-md:min-h-11 pointer-coarse:min-h-11",
          )}
        >
          <ChevronRight
            className={cn("size-4 shrink-0 text-muted-foreground", open && "rotate-90")}
          />
          {/* A phone has room for how it begins on a line of its own. */}
          <span className="flex min-w-0 flex-1 items-baseline gap-x-2.5 max-md:flex-wrap">
            <span className="label shrink-0 text-muted-foreground tabular-nums">{note}</span>
            <span className="shrink-0">{label}</span>
            {size !== undefined && (
              <span className="shrink-0 text-muted-foreground tabular-nums">{tokens(size)}</span>
            )}
            <span className="min-w-0 flex-1 truncate text-muted-foreground max-md:order-last max-md:basis-full max-md:empty:hidden">
              {!open && begins && brief(begins.text).replaceAll(/\s+/g, " ")}
            </span>
            <span className="label flex shrink-0 gap-2.5 text-muted-foreground max-md:ml-auto">
              {end}
            </span>
          </span>
        </button>
        {beside}
      </div>
      {open && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-2 px-4.5 pb-3 md:pl-10.5">
          {head && <Facts of={{ ...head, ...facts }} />}
          {text !== undefined && (words || !head) && (
            <Block code={language === "json" ? pretty(words) : words} language={language}>
              {!text && m.timeline_blank()}
            </Block>
          )}
          {error && <p className="ui text-stuck">{m.timeline_whole_failed()}</p>}
          {more}
        </div>
      )}
    </div>
  )
}

function pretty(json: string) {
  try {
    return JSON.stringify(JSON.parse(json), undefined, 2)
  } catch {
    return json
  }
}
