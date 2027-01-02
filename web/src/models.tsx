import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronDown } from "lucide-react"
import { type ReactNode, useEffect, useId, useState } from "react"

import { arrange, setOwnModels, useAgents } from "@/lib/agents"
import {
  briefly,
  canDraw,
  confirmModel,
  doubt,
  effortsOf,
  hasModels,
  isCompatible,
  mayTranscribe,
  isConnected,
  listOf,
  type Model,
  model,
  modelProviders,
  ownUses,
  providerName,
  purpose,
  type Reason,
  reason,
  same,
  searches,
  servesNow,
  setModels,
  talksWith,
  type Target,
  transcriber,
  troubleOf,
  type Use,
  useChange,
  useModels,
  useOffers,
  uses,
  withOwn,
} from "@/lib/models"
import { plain } from "@/lib/plain"
import { when } from "@/lib/when"
import { OneOf } from "@/one-of"
import { Ordered } from "@/ordered"
import { Asking } from "@/asking"
import { Card, lineOf, Onward, Part, pressable } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { GetModelsResponse, ModelProblem_Kind } from "@rpc/letterati/v1/models_pb"
import { Button } from "@/ui/button"
import {
  Combobox,
  ComboboxCollection,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxGroup,
  ComboboxInput,
  ComboboxItem,
  ComboboxLabel,
  ComboboxList,
} from "@/ui/combobox"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** A model may get into trouble and out of it while one looks. */
export const looking = { every: 10_000 }

/** Which models are taken for each use, by all who have none of their own. */
export function DefaultModels({
  choose,
}: {
  /** The page was opened to choose one to talk with. */
  choose?: boolean
}) {
  const { data, error, refetch } = useModels(looking)
  // One that has no list yet, and is to get one.
  const [begun, begin] = useState<Use>()
  if (error && !data) return <ReadFailed again={refetch} />
  if (!data) return null
  const none = !hasModels(data)
  // What was chosen is kept, and is there to be seen.
  if (none && uses.every((use) => listOf(data, use).length === 0)) return <ConnectFirst />
  const bare = (use: Use) => use !== "chat" && use !== begun && listOf(data, use).length === 0
  // Those that follow each other without one share a card.
  const parts: Use[][] = []
  for (const use of uses) {
    const before = parts.at(-1)
    if (before && bare(use) && bare(before[0]!)) before.push(use)
    else parts.push([use])
  }
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-8">
      {none && <ConnectFirst />}
      <Offers />
      {parts.map((some) => {
        const use = some[0]!
        const list = listOf(data, use)
        if (bare(use))
          return (
            <Card key={use}>
              {some.map((one) => (
                <section key={one} aria-label={purpose(one)} className={lineOf}>
                  <div className="min-w-0 flex-1 basis-60">
                    <h2 className="ui">{purpose(one)}</h2>
                    <p className="remark text-pretty text-muted-foreground">{ruleOf(one, [])}</p>
                  </div>
                  {!none && (
                    <Button
                      variant="outline"
                      className="max-md:h-11"
                      aria-label={m.models_choose_for({ use: purpose(one) })}
                      onClick={() => begin(one)}
                    >
                      {m.models_choose()}
                    </Button>
                  )}
                </section>
              ))}
            </Card>
          )
        return (
          <Part key={use} title={purpose(use)}>
            <p className="remark text-pretty text-muted-foreground">{ruleOf(use, list)}</p>
            {(!none || list.length > 0) && (
              <Card>
                <List
                  use={use}
                  all={data}
                  list={list}
                  save={(to, everywhere) => setModels(use, to, undefined, everywhere)}
                  common
                  wanted={use === begun || (choose && use === "chat")}
                />
              </Card>
            )}
          </Part>
        )
      })}
    </div>
  )
}

/** Which models an agent has: the default ones, or its own. */
export function AgentModels({ agent }: { agent: Agent }) {
  const { data, error, refetch } = useModels(looking)
  if (error && !data) return <ReadFailed again={refetch} />
  if (!data) return null
  const none = !hasModels(data)
  if (none && ownUses.every((use) => !agent[use] && listOf(data, use).length === 0))
    return <ConnectFirst />
  return (
    <>
      {none && <ConnectFirst />}
      <Part title={m.models_model()}>
        <Card>
          {ownUses.map((use) => (
            <AgentList key={use} agent={agent} use={use} all={data} />
          ))}
        </Card>
      </Part>
    </>
  )
}

const ConnectFirst = () => (
  <Card>
    <Onward to="/admin/providers" label={m.models_model()}>
      {m.models_none()}
    </Onward>
  </Card>
)

/** How the models of a list are taken, and where with that goes what is sent. */
function ruleOf(use: Use, list: Target[]) {
  if (use === "chat") return m.rule_chat()
  if (use === "outside") return list.length > 0 ? m.rule_outside() : m.rule_outside_none()
  if (use === "background") return list.length > 0 ? m.rule_background() : m.rule_background_none()
  if (use === "search") return list.length > 0 ? m.rule_search() : m.rule_search_none()
  if (use === "draw") return list.length > 0 ? m.rule_draw() : m.rule_draw_none()
  return list.length > 0 ? m.rule_hearing() : m.rule_hearing_none()
}

/** Whether two lists have the same in the same order. */
const alike = (a: Target[], b: Target[]) =>
  a.length === b.length &&
  a.every((of, i) => same(of, b[i]) && (of.effort ?? "") === (b[i]!.effort ?? ""))

/** Whether one that is in trouble is left out for a while. The others are asked each time,
 * and what passes by itself is not worth a word there. */
const waitsFor = (use: Use) => use === "chat" || use === "outside" || use === "background"

/** Which of a list is taken now. */
const taken = (use: Use, list: Target[], all: GetModelsResponse) =>
  (waitsFor(use) ? servesNow(list, all) : list.find((of) => isConnected(of, all))) ?? list[0]

/** Which of those that an agent talks with is taken for a use that has no list, where one
 * will do. */
function standIn(use: Use, chat: Target[], all: GetModelsResponse) {
  if (use === "chat" || use === "draw") return undefined
  return use === "search"
    ? chat.find((of) => isConnected(of, all) && searches(of))
    : taken(use, chat, all)
}

/** The model that is taken for a use, and what is up with it. */
function Now({
  use,
  list,
  chat,
  own,
  all,
}: {
  use: Use
  list: Target[]
  chat: Target[]
  /** Whether the list is the agent's own. */
  own: boolean
  all: GetModelsResponse
}) {
  const named = useNamed({ use })
  const now = taken(use, list, all)
  if (!now) {
    const other = standIn(use, chat, all)
    return (
      <span className="truncate">
        {other
          ? m.status_as_chat({ model: named(other).label })
          : use === "chat"
            ? m.status_no_model()
            : m.status_unused()}
      </span>
    )
  }
  const trouble = troubleOf(now, all)
  const place = list.indexOf(now) + 1
  return (
    <span className="flex min-w-0 flex-wrap items-baseline justify-end gap-x-3">
      <span className="min-w-0 truncate">{named(now).label}</span>
      {trouble && (waitsFor(use) || trouble.stuck) ? (
        <span className={cn("remark", trouble.stuck ? "text-stuck" : "text-fault")}>
          {briefly(trouble.kind)}
        </span>
      ) : (
        place > 1 && <span className="remark text-caution">{m.status_place({ place })}</span>
      )}
      {own && <span className="remark">{m.list_own()}</span>}
    </span>
  )
}

/** What an agent has for one use, and below it, once it is opened, the way to change that. */
function AgentList({
  agent,
  use,
  all,
}: {
  agent: Agent
  use: (typeof ownUses)[number]
  all: GetModelsResponse
}) {
  const id = useId()
  const named = useNamed({ use })
  const common = listOf(all, use)
  const own = agent[use]?.models
  // To talk with, it may have them in another order than they are in its list.
  const talks = talksWith(agent, all)
  const arranged = use === "chat" ? agent.arranged : undefined
  const line = use === "chat" ? talks : (own ?? common)
  // Its own begin with the default ones. Where there are none to talk with, nothing can
  // be kept before the first is chosen.
  const [begun, setBegun] = useState(false)
  const set = useChange((to?: Target[]) => setOwnModels(agent.id, use, to))
  const restore = useChange(() => arrange(agent.id))
  const is = own || begun ? "own" : "same"
  // Whether the user is being asked, since its own list goes away with the default one.
  const [asked, setAsked] = useState(false)
  const lost = own?.length && !alike(own, common)
  // What waits for the user in its own list is not to be looked for.
  const [open, setOpen] = useState(() => !!own?.some((of) => troubleOf(of, all)?.stuck))
  const names = (list: Target[]) =>
    list
      .map((of) => {
        const { label } = named(of)
        return isConnected(of, all) ? label : m.list_unconnected({ model: label })
      })
      .join(m.list_separator())

  function choose(to?: string) {
    // Pressing the chosen one again would leave none.
    if (!to || to === is || set.isPending) return
    if (to === "same" && lost) {
      set.reset()
      return setAsked(true)
    }
    const nothing = use === "chat" && common.length === 0
    setBegun(to === "own" && nothing)
    if (to === "own" && !nothing) set.mutate(line)
    else if (own) set.mutate(undefined)
  }

  return (
    <section aria-labelledby={id} className="border-t first:border-t-0">
      <button
        type="button"
        aria-labelledby={id}
        aria-describedby={`${id}-now`}
        aria-expanded={open}
        className={cn(lineOf, pressable, "w-full flex-nowrap text-left")}
        onClick={() => setOpen(!open)}
      >
        <span id={id} className="shrink-0">
          {purpose(use)}
        </span>
        <span
          id={`${id}-now`}
          className="flex min-w-0 items-center gap-2.5 text-right text-muted-foreground"
        >
          <Now
            use={use}
            list={line}
            // What Letterati does by itself goes by the list as the user has it.
            chat={use === "background" ? (agent.chat?.models ?? listOf(all, "chat")) : talks}
            own={!!own}
            all={all}
          />
          <ChevronDown className={cn("size-4 shrink-0", open && "rotate-180")} />
        </span>
      </button>
      {open && (
        <div className="border-t">
          <ToggleGroup
            aria-labelledby={id}
            variant="outline"
            className="px-4.5 py-2.5"
            value={[is]}
            onValueChange={([next]) => choose(next)}
          >
            <ToggleGroupItem value="same" className="max-md:h-11">
              {m.list_same()}
            </ToggleGroupItem>
            <ToggleGroupItem value="own" className="max-md:h-11">
              {m.list_own()}
            </ToggleGroupItem>
          </ToggleGroup>
          {arranged && !asked && (
            <div className="remark flex flex-wrap items-center gap-x-3 px-4.5 pb-2 text-muted-foreground">
              <p className="wrap-anywhere">
                {(arranged.byAgent ? m.list_arranged_by : m.list_arranged_by_you)({
                  name: agent.name,
                  time: arranged.at ? when(timestampMs(arranged.at)) : "",
                })}
              </p>
              <Button
                variant="link"
                className="remark h-auto p-0 max-md:h-11"
                disabled={restore.isPending}
                onClick={() => restore.mutate(undefined)}
              >
                {own ? m.list_arranged_back_own() : m.list_arranged_back()}
              </Button>
            </div>
          )}
          {is === "same" && use === "chat" && common.length > 0 ? (
            <div className="border-t">
              <List use={use} all={all} list={talks} save={(to) => arrange(agent.id, to)} fixed />
            </div>
          ) : is === "same" ? (
            common.length > 0 && (
              <p className="remark px-4.5 pb-3 wrap-anywhere text-muted-foreground">
                {names(common)}
              </p>
            )
          ) : asked && own ? (
            <Asking
              text={m.list_same_ask({ models: names(own) })}
              yes={m.list_same_yes()}
              no={m.provider_keep()}
              busy={set.isPending}
              act={() => set.mutate(undefined, { onSuccess: () => setAsked(false) })}
              close={() => setAsked(false)}
            />
          ) : (
            <div className="border-t">
              <List
                use={use}
                all={all}
                list={own ? line : []}
                save={(to) => setOwnModels(agent.id, use, to)}
              />
            </div>
          )}
          {(set.error ?? restore.error) && (
            <div className="px-4.5 py-3">
              <Why reason={reason(set.error ?? restore.error) ?? { text: m.models_failed() }} />
            </div>
          )}
        </div>
      )}
    </section>
  )
}

/** What there is to say of a model or a voice beside its name: that it is in trouble, or
 * that it is the one that answers now, unless that goes without saying. */
export function State({
  of,
  line,
  waits,
  all,
  say = briefly,
}: {
  of: Target
  line: Target[]
  /** Whether one that is in trouble is left out for a while. */
  waits: boolean
  all: GetModelsResponse
  say?(kind: ModelProblem_Kind): string
}) {
  const trouble = troubleOf(of, all)
  if (trouble && (waits || trouble.stuck)) {
    const why = say(trouble.kind)
    return (
      <>
        <p className={cn("remark", trouble.stuck ? "text-stuck" : "text-fault")}>
          {waits && trouble.until ? m.list_until({ why, time: when(trouble.until) }) : why}
        </p>
        {!isConnected(of, all) && (
          <Link
            to="/admin/providers"
            search={{ change: of.provider }}
            className="caption text-primary underline underline-offset-3"
          >
            {m.provider_connect()}
          </Link>
        )}
      </>
    )
  }
  if (!waits || same(of, line[0]) || !same(of, servesNow(line, all))) return null
  return <p className="caption text-done">{m.list_now()}</p>
}

/** The levels have the names that the providers give them, in every language. */
const levelName = (effort: string) => plain(effort) || m.list_effort_default()

const called = (agents: Agent[]) => agents.map((a) => a.name).join(m.list_separator())

/** The models for a use, in the order in which they are taken. */
function List({
  use,
  all,
  list,
  save,
  wanted,
  common,
  fixed,
}: {
  use: Use
  all: GetModelsResponse
  list: Target[]
  save(list: Target[], everywhere?: Target): Promise<unknown>
  /** The page was opened to add one. */
  wanted?: boolean
  /** It is the default one, which others may be changed along with. */
  common?: boolean
  /** Which there are is decided elsewhere. */
  fixed?: boolean
}) {
  const named = useNamed({ use })
  const offers = useOffers(useConnected(use), use === "draw")
  const agents = useAgents() ?? []
  // The one that was added last, until the user has said whether others are to have it, too.
  const [added, setAdded] = useState<Target>()
  const lack = added && list.some((of) => same(of, added)) ? withOwn(agents, use, added, false) : []
  const spread = useChange((of: Target) => save(list, of))

  /** What to ask before one goes that agents have in lists of their own. */
  function alsoIn(of: Target) {
    const having = common ? withOwn(agents, use, of, true) : []
    if (having.length === 0) return
    const last = use === "chat" ? having.filter((a) => a.chat?.models.length === 1) : []
    const ask = m.list_out_also({ name: named(of).label, agents: called(having) })
    return {
      ask: last.length > 0 ? `${ask}${m.list_out_last({ agents: called(last) })}` : ask,
      only: m.list_out_default(),
      all: m.list_out_all(),
    }
  }

  return (
    <>
      <Ordered
        list={list}
        save={save}
        keyOf={(of) => model(of.provider, of.model).value}
        nameOf={(of) => named(of).label}
        // The last one to talk with cannot be taken out.
        least={fixed ? Infinity : use === "chat" ? 1 : 0}
        alsoIn={alsoIn}
        renderRow={(of, placed, change) => {
          const { label } = named(of)
          const offer = offers.find((o) => o.provider === of.provider)
          const efforts = use === "hearing" || use === "draw" ? [] : effortsOf(of, all, offer)
          return (
            <div className="flex min-w-0 flex-1 items-center gap-x-2 max-md:flex-wrap">
              <div className="min-w-0 flex-1 max-md:basis-full">
                <p className="ui wrap-anywhere">{label}</p>
                <div className="flex flex-wrap gap-x-3">
                  <p className="caption text-muted-foreground">{providerName(of.provider)}</p>
                  {/* Only to talk with and for background jobs is one left out for a while. The
                    others are asked each time, and what passes by itself is not worth a
                    word there. */}
                  <State of={of} line={placed} waits={waitsFor(use)} all={all} />
                </div>
              </div>
              {efforts.length > 0 && (
                <div className="flex min-w-0 max-md:-ml-2">
                  <OneOf
                    label={m.list_effort({ model: label })}
                    value={of.effort ?? ""}
                    choices={["", ...efforts].map((one) => [one, levelName(one)])}
                    choose={(effort) =>
                      effort !== (of.effort ?? "") &&
                      change(
                        { ...of, effort },
                        m.list_effort_set({ model: label, effort: levelName(effort) }),
                      )
                    }
                  />
                </div>
              )}
            </div>
          )
        }}
        renderAdd={
          hasModels(all) && !fixed
            ? (id, placed, add) => (
                <Add
                  id={id}
                  use={use}
                  list={placed}
                  add={(to) => add(to).then(() => common && setAdded(to))}
                  wanted={wanted}
                />
              )
            : undefined
        }
        renderWhy={(error) => <Why reason={reason(error) ?? { text: m.models_failed() }} />}
      />
      {added && lack.length > 0 && (
        <section
          aria-label={m.list_in_also_label()}
          className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t px-4.5 py-2.5"
        >
          <p className="ui min-w-0 text-pretty wrap-anywhere">
            {m.list_in_also({ name: named(added).label, agents: called(lack) })}
          </p>
          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              className="max-md:h-11"
              disabled={spread.isPending}
              onClick={() => setAdded(undefined)}
            >
              {m.list_in_default()}
            </Button>
            <Button
              variant="outline"
              className="max-md:h-11"
              disabled={spread.isPending}
              onClick={() => spread.mutate(added)}
            >
              {m.list_in_all()}
            </Button>
          </div>
          {spread.error && <Why reason={reason(spread.error) ?? { text: m.models_failed() }} />}
        </section>
      )}
    </>
  )
}

/** Chooses one more for a list, from all that can do what it is for. */
function Add({
  id,
  use,
  list,
  add,
  wanted,
}: {
  id: string
  use: Use
  list: Target[]
  add(to: Target): Promise<unknown>
  wanted?: boolean
}) {
  useEffect(() => {
    if (wanted) document.getElementById(id)?.focus()
  }, [wanted, id])
  const providers = useConnected(use)
  const offers = useOffers(providers, use === "draw")
  const nobody =
    use === "search"
      ? offers.every((o) => o.data && !o.data.some((i) => i.searches)) && m.models_search_nobody()
      : use === "draw"
        ? offers.every((o) => o.data?.length === 0) && m.models_draw_nobody()
        : use === "hearing" &&
          !providers.some((p) => transcriber(p) || mayTranscribe(p)) &&
          m.models_hearing_nobody()
  if (nobody) return <p className="remark text-pretty text-muted-foreground">{nobody}</p>
  return (
    <ModelPicker
      id={id}
      use={use}
      choose={(to) => to && add(to)}
      only={(to) =>
        (use !== "search" || to.searches) &&
        !list.some((of) => same(of, { provider: to.provider, model: to.id }))
      }
      instead={
        use === "hearing"
          ? (from) => {
              const its = transcriber(from)
              return its ? [model(from, its)] : mayTranscribe(from) ? undefined : []
            }
          : undefined
      }
      label={<label htmlFor={id}>{m.list_add()}</label>}
    />
  )
}

/** The providers that are connected and have models, or those of them that there is something
 * of for a use. */
const useConnected = (use?: Use) =>
  modelProviders(useModels().data).filter((p) => use !== "draw" || canDraw(p))

/** What a model is called, as far as its provider says. `of` are the only providers that
 * matter, where not all do, and those that draw have a list of their own. */
export function useNamed({ of, use }: { of?: string[]; use?: Use } = {}) {
  const connected = useConnected(use).filter((p) => !of || of.includes(p))
  const offers = useOffers(connected, use === "draw")
  return (to: Target) =>
    offers.find((o) => o.provider === to.provider)?.data?.find((o) => o.id === to.model) ??
    model(to.provider, to.model)
}

/** Says which of the providers did not tell what they have, or have no list. */
export function Offers() {
  return useOffers(useConnected()).map((o) => {
    if (o.data?.length === 0 && isCompatible(o.provider))
      return (
        <p key={o.provider} className="remark text-muted-foreground">
          {m.models_unlisted({ provider: providerName(o.provider) })}
        </p>
      )
    const why = o.error && reason(o.error)
    return why && <Why key={o.provider} reason={why} />
  })
}

/** Chooses a model from all that is connected. */
export function ModelPicker({
  id,
  use,
  chosen,
  choose: save,
  unset,
  only,
  instead,
  more,
  stacked,
  label,
  children,
}: {
  id: string
  /** What it is for, where that is more than to talk with. */
  use?: Use
  /** The one that is chosen now. */
  chosen?: Target
  /** Without any it is what `unset` says. */
  choose(to?: Target): unknown
  /** What it is called to choose none. Without it one cannot. */
  unset?: string
  /** Which there are to choose. */
  only?(model: Model): boolean
  /** Which a provider has for this, where that is not what it lists. */
  instead?(provider: string): Model[] | undefined
  /** Stands last among them, and opens something in place of choosing one. */
  more?: { label: string; open(): void }
  /** It stands below its label, as wide as there is room. */
  stacked?: boolean
  label: ReactNode
  /** Stands behind it. */
  children?: ReactNode
}) {
  const providers = useConnected(use)
  const offers = useOffers(providers, use === "draw")
  // What stands in the field while one searches. Were it left to the field, that
  // would go back to what is chosen as soon as what was typed adds to the list.
  const [text, setText] = useState<string>()
  const typed = text?.trim()
  const choose = useChange(async ({ to, sure }: { to: Model; sure?: boolean }) => {
    if (sure) await confirmModel({ provider: to.provider, model: to.id })
    return save(to.id ? { provider: to.provider, model: to.id } : undefined)
  })
  const asked = choose.variables?.to
  const question = choose.error && asked && doubt(choose.error, asked.label)
  const named = useNamed({ use })
  const none = unset === undefined ? undefined : model("", "", unset)
  // A compatible provider may have more than it lists, and need not list any: what
  // is typed can be chosen as it stands.
  const mayBe = (to: Model) => !only || only(to)
  const anyName = providers.some((p) => isCompatible(p) && mayBe(model(p, "")))
  const groups = offers
    .map((o) => {
      const items = (instead?.(o.provider) ?? o.data ?? []).filter(mayBe)
      const unlisted =
        anyName &&
        typed &&
        isCompatible(o.provider) &&
        mayBe(model(o.provider, typed)) &&
        !items.some((i) => i.id === typed || i.label === typed)
      return {
        value: o.provider,
        items: unlisted ? [...items, model(o.provider, typed)] : items,
      }
    })
    .filter((g) => g.items.length)
  if (none) groups.unshift({ value: "", items: [none] })
  const further = more && model("", "more", more.label)
  if (further) groups.push({ value: "more", items: [further] })
  const now = choose.isPending ? asked : chosen ? named(chosen) : none

  return (
    <>
      <div className="ui flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        {label}
        {providers.length > 0 && (
          <div className={cn("flex min-w-0 items-center gap-2 max-md:w-full", stacked && "w-full")}>
            <Combobox
              items={groups}
              value={now ?? null}
              // Emptying the field is how one starts to search, not a choice.
              onValueChange={(next: Model | null) => {
                if (next && next.value === further?.value) return more?.open()
                if (next) choose.mutate({ to: next })
              }}
              inputValue={text ?? now?.label ?? ""}
              onInputValueChange={(next, { reason: why }) =>
                setText(why === "input-change" || why === "input-clear" ? next : undefined)
              }
              onOpenChange={(open) => !open && setText(undefined)}
              autoHighlight
              isItemEqualToValue={(a: Model, b: Model) => a.value === b.value}
            >
              <ComboboxInput
                id={id}
                placeholder={m.models_choose()}
                className={cn("min-w-0 max-md:h-11 max-md:flex-1", stacked ? "flex-1" : "w-72")}
              />
              <ComboboxContent>
                <ComboboxEmpty>
                  {offers.some((o) => o.isPending)
                    ? m.models_loading()
                    : anyName
                      ? m.models_type()
                      : m.models_no_match()}
                </ComboboxEmpty>
                <ComboboxList>
                  {(group: (typeof groups)[number]) => (
                    <ComboboxGroup
                      key={group.value}
                      items={group.items}
                      className={cn(group.value === further?.id && "mt-1 border-t pt-1")}
                    >
                      {group.value && group.value !== further?.id && (
                        <ComboboxLabel>{providerName(group.value)}</ComboboxLabel>
                      )}
                      <ComboboxCollection>
                        {(item: Model) => (
                          <ComboboxItem key={item.value} value={item} className="max-md:min-h-11">
                            {item.label}
                          </ComboboxItem>
                        )}
                      </ComboboxCollection>
                    </ComboboxGroup>
                  )}
                </ComboboxList>
              </ComboboxContent>
            </Combobox>
            {children}
          </div>
        )}
      </div>
      {choose.isPending && asked && isCompatible(asked.provider) && (
        <output className="caption text-muted-foreground">
          {m.models_trying({ model: asked.label })}
        </output>
      )}
      {question && (
        <div role="alert" className="grid justify-items-start gap-2">
          <p className="ui text-pretty wrap-anywhere">{question}</p>
          <Button
            variant="outline"
            className="max-md:h-11"
            onClick={() => choose.mutate({ to: asked, sure: true })}
          >
            {m.context_confirm()}
          </Button>
        </div>
      )}
      {choose.error && !question && (
        <Why reason={reason(choose.error) ?? { text: m.models_failed() }} />
      )}
    </>
  )
}

export const Actions = ({ children }: { children: ReactNode }) => (
  <div className="flex flex-wrap gap-2">{children}</div>
)

export const Outside = ({ href, children }: { href: string; children: ReactNode }) => (
  <a
    href={href}
    target="_blank"
    rel="noreferrer"
    className="caption text-primary underline underline-offset-3"
  >
    {children}
  </a>
)

export function Why({ reason: { text, detail } }: { reason: Reason }) {
  return (
    <div role="alert" className="grid gap-1">
      <p className="ui text-stuck">{text}</p>
      {detail && <p className="remark break-words text-muted-foreground">{detail}</p>}
    </div>
  )
}
