import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowDown, ArrowUp, GripVertical, X } from "lucide-react"
import { type PointerEvent, type ReactNode, useId, useLayoutEffect, useRef, useState } from "react"

import { setOwnModels } from "@/lib/agents"
import {
  briefly,
  canDraw,
  effortsOf,
  isCompatible,
  isConnected,
  listOf,
  type Model,
  model,
  mostModels,
  ownUses,
  providerName,
  purpose,
  type Reason,
  reason,
  same,
  servesNow,
  setModels,
  type Target,
  transcriber,
  troubleOf,
  type Use,
  useChange,
  useModels,
  useOffers,
  uses,
} from "@/lib/models"
import { plain } from "@/lib/plain"
import { when } from "@/lib/when"
import { OneOf } from "@/one-of"
import { Card, Onward, Part } from "@/page"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { GetModelsResponse } from "@rpc/letterati/v1/models_pb"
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
export function DefaultModels() {
  const { data, error } = useModels(looking)
  if (error && !data) return <p className="ui text-stuck">{m.models_failed()}</p>
  if (!data) return null
  const none = data.providers.every((p) => !p.connected)
  // What was chosen is kept, and is there to be seen.
  if (none && uses.every((use) => listOf(data, use).length === 0)) return <ConnectFirst />
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-8">
      {none && <ConnectFirst />}
      <Offers />
      {uses.map((use) => {
        const list = listOf(data, use)
        return (
          <Part key={use} title={purpose(use)}>
            <p className="remark text-pretty text-muted-foreground">{ruleOf(use, list)}</p>
            {(!none || list.length > 0) && (
              <Card>
                <List use={use} all={data} list={list} save={(to) => setModels(use, to)} />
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
  const { data, error } = useModels(looking)
  if (error && !data) return <p className="ui text-stuck">{m.models_failed()}</p>
  if (!data) return null
  const none = data.providers.every((p) => !p.connected)
  if (none && ownUses.every((use) => !agent[use] && listOf(data, use).length === 0))
    return <ConnectFirst />
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      {none && <ConnectFirst />}
      {ownUses.map((use) => (
        <Card key={use}>
          <AgentList agent={agent} use={use} all={data} />
        </Card>
      ))}
    </div>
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
  if (use === "search") return list.length > 0 ? m.rule_search() : m.rule_search_none()
  if (use === "draw") return list.length > 0 ? m.rule_draw() : m.rule_draw_none()
  return list.length > 0 ? m.rule_hearing() : m.rule_hearing_none()
}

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
  // Its own begin with the default ones. Where there are none to talk with, nothing can
  // be kept before the first is chosen.
  const [begun, setBegun] = useState(false)
  const set = useChange((to?: Target[]) => setOwnModels(agent.id, use, to))
  const is = own || begun ? "own" : "same"

  function choose(to?: string) {
    // Pressing the chosen one again would leave none.
    if (!to || to === is || set.isPending) return
    const nothing = use === "chat" && common.length === 0
    setBegun(to === "own" && nothing)
    if (to === "own" && !nothing) set.mutate(common)
    else if (own) set.mutate(undefined)
  }

  return (
    <section aria-labelledby={id}>
      <div className="ui flex min-h-13 flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4.5 py-2">
        <h2 id={id} className="ui">
          {purpose(use)}
        </h2>
        <ToggleGroup
          aria-labelledby={id}
          variant="outline"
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
      </div>
      {is === "same" ? (
        <p className="remark px-4.5 pb-3 wrap-anywhere text-muted-foreground">
          {common
            .map((of) => {
              const { label } = named(of)
              return isConnected(of, all) ? label : m.list_unconnected({ model: label })
            })
            .join(m.list_separator()) || (use === "chat" ? m.agent_none() : ruleOf(use, common))}
        </p>
      ) : (
        <div className="border-t">
          <List
            use={use}
            all={all}
            list={own ?? []}
            save={(to) => setOwnModels(agent.id, use, to)}
          />
        </div>
      )}
      {set.error && (
        <div className="px-4.5 pb-3">
          <Why reason={reason(set.error) ?? { text: m.models_failed() }} />
        </div>
      )}
    </section>
  )
}

/** What there is to say of a model beside its name: that it is in trouble, or that
 * it is the one that answers now, unless that goes without saying. */
function State({
  of,
  line,
  use,
  all,
}: {
  of: Target
  line: Target[]
  use: Use
  all: GetModelsResponse
}) {
  const trouble = troubleOf(of, all)
  // Only to talk with is one left out for a while. The others are asked each time, and
  // what passes by itself is not worth a word there.
  const waits = use === "chat" || use === "outside"
  if (trouble && (waits || trouble.stuck)) {
    const why = briefly(trouble.kind)
    return (
      <>
        <p className={cn("remark", trouble.stuck ? "text-stuck" : "text-fault")}>
          {waits && trouble.until ? m.list_until({ why, time: when(trouble.until) }) : why}
        </p>
        {!isConnected(of, all) && (
          <Link to="/admin/providers" className="caption text-primary underline underline-offset-3">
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

/** Tells one order of models from another. */
const names = (of: Target[]) => of.map((one) => model(one.provider, one.model).value).join("\n")

/** The models for a use, in the order in which they are taken. */
function List({
  use,
  all,
  list,
  save,
}: {
  use: Use
  all: GetModelsResponse
  list: Target[]
  save(list: Target[]): Promise<unknown>
}) {
  const id = useId()
  const named = useNamed({ use })
  const offers = useOffers(useConnected(use), use === "draw")
  const set = useChange(save)
  const add = useChange((to: Target) => save([...list, to]))
  const [told, setTold] = useState("")
  // The one that is being dragged, and the order it would leave behind.
  const [held, setHeld] = useState<{ of: Target; order: Target[] }>()
  const rows = useRef<HTMLOListElement>(null)
  // Where the hand goes on once the list is as it was asked to be. What it pressed
  // is moved or gone by then, and with that the focus would be lost.
  const next = useRef<{ list: string; id: string }>(undefined)
  // The rows stay where they are in the page while one is dragged, since one that is
  // moved there lets go of the pointer. Only what is seen follows it.
  const placed = set.isPending ? set.variables : list
  const shown = held?.order ?? placed
  useLayoutEffect(() => {
    if (next.current?.list !== names(placed)) return
    document.getElementById(next.current.id)?.focus()
    next.current = undefined
  })
  // One change at a time: each is made to what the one before it left.
  const busy = set.isPending || add.isPending

  const change = (order: Target[], done: string) =>
    set.mutate(order, {
      onSuccess: () => setTold(done),
      onSettled: () => setHeld(undefined),
    })
  const moved = (order: Target[], to: number) =>
    change(
      order,
      m.list_moved({ model: named(order[to]!).label, place: to + 1, count: order.length }),
    )

  function move(at: number, by: 1 | -1) {
    const to = at + by
    if (busy || held || to < 0 || to >= list.length) return
    const order = list.with(at, list[to]!).with(to, list[at]!)
    // At the end of its way only the way back is left.
    const back = to === 0 ? "down" : to === list.length - 1 ? "up" : undefined
    next.current = { list: names(order), id: `${id}-${to}-${back ?? (by < 0 ? "up" : "down")}` }
    moved(order, to)
  }

  function remove(at: number) {
    if (busy || held) return
    const rest = list.toSpliced(at, 1)
    const after = Math.min(at, rest.length - 1)
    // The last one to talk with cannot be taken out.
    const none = after < 0 || (use === "chat" && rest.length === 1)
    next.current = { list: names(rest), id: none ? `${id}-add` : `${id}-${after}-out` }
    change(rest, m.list_removed({ model: named(list[at]!).label }))
  }

  function think(at: number, effort: string) {
    const of = list[at]!
    if (busy || held || effort === (of.effort ?? "")) return
    set.mutate(list.with(at, { ...of, effort }), {
      onSuccess: () =>
        setTold(m.list_effort_set({ model: named(of).label, effort: levelName(effort) })),
    })
  }

  function take(event: PointerEvent, of: Target) {
    if (busy || event.button !== 0) return
    event.currentTarget.setPointerCapture(event.pointerId)
    setHeld({ of, order: list })
  }
  function drag(event: PointerEvent) {
    if (!held || busy) return
    const others = held.order.filter((of) => !same(of, held.of))
    // It stands behind all whose middle the pointer has passed.
    const to = others.filter((of) => {
      const row = rows.current!.children[list.findIndex((one) => same(one, of))]
      const { top, height } = row?.getBoundingClientRect() ?? { top: 0, height: 0 }
      return event.clientY > top + height / 2
    }).length
    if (!same(held.order[to], held.of))
      setHeld({ of: held.of, order: others.toSpliced(to, 0, held.of) })
  }
  function drop() {
    if (!held || busy) return
    if (names(held.order) === names(list)) return setHeld(undefined)
    moved(
      held.order,
      held.order.findIndex((of) => same(of, held.of)),
    )
  }

  const several = placed.length > 1
  const full = placed.length === mostModels
  const adds = !full && all.providers.some((p) => p.connected)
  const more = adds || full || !!set.error
  return (
    <>
      {placed.length > 0 && (
        <ol ref={rows} className={cn("grid", !more && "[&>li:last-child]:border-b-0")}>
          {placed.map((of, i) => {
            const { label, value } = named(of)
            const at = shown.findIndex((one) => same(one, of))
            const offer = offers.find((o) => o.provider === of.provider)
            const efforts = use === "hearing" || use === "draw" ? [] : effortsOf(of, all, offer)
            const button = (does: "up" | "down" | "out") => ({
              id: `${id}-${i}-${does}`,
              variant: "ghost" as const,
              size: "icon" as const,
              className: "text-muted-foreground max-md:size-11",
            })
            return (
              <li
                key={value}
                style={{ order: at }}
                className={cn(
                  "flex items-center gap-2 border-b py-1.5 pr-2 pl-4.5 max-md:pr-0.5",
                  several && "pl-1.5 max-md:pl-0",
                  same(of, held?.of) && "bg-muted",
                )}
              >
                {several && (
                  // For a hand alone: whoever cannot drag has the buttons.
                  <span
                    aria-hidden
                    data-grip
                    className="caption flex h-8 shrink-0 cursor-grab touch-none items-center gap-0.5 px-1 text-muted-foreground tabular-nums select-none active:cursor-grabbing max-md:h-11"
                    onPointerDown={(event) => take(event, of)}
                    onPointerMove={drag}
                    onPointerUp={drop}
                    onPointerCancel={() => !busy && setHeld(undefined)}
                  >
                    <GripVertical className="size-4" />
                    <span className="w-2 text-center">{at + 1}</span>
                  </span>
                )}
                <div className="flex min-w-0 flex-1 items-center gap-x-2 max-md:flex-wrap">
                  <div className="min-w-0 flex-1 max-md:basis-full">
                    <p className="ui wrap-anywhere">{label}</p>
                    <div className="flex flex-wrap gap-x-3">
                      <p className="caption text-muted-foreground">{providerName(of.provider)}</p>
                      <State of={of} line={placed} use={use} all={all} />
                    </div>
                  </div>
                  {efforts.length > 0 && (
                    <div className="flex min-w-0 max-md:-ml-2">
                      <OneOf
                        label={m.list_effort({ model: label })}
                        value={of.effort ?? ""}
                        choices={["", ...efforts].map((one) => [one, levelName(one)])}
                        choose={(to) => think(i, to)}
                      />
                    </div>
                  )}
                </div>
                <div className="flex shrink-0">
                  {several && (
                    <>
                      <Button
                        {...button("up")}
                        aria-label={m.list_up({ model: label })}
                        disabled={i === 0}
                        onClick={() => move(i, -1)}
                      >
                        <ArrowUp />
                      </Button>
                      <Button
                        {...button("down")}
                        aria-label={m.list_down({ model: label })}
                        disabled={i === placed.length - 1}
                        onClick={() => move(i, 1)}
                      >
                        <ArrowDown />
                      </Button>
                    </>
                  )}
                  {(several || use !== "chat") && (
                    <Button
                      {...button("out")}
                      aria-label={m.list_out({ model: label })}
                      onClick={() => remove(i)}
                    >
                      <X />
                    </Button>
                  )}
                </div>
              </li>
            )
          })}
        </ol>
      )}
      <div className={cn("grid gap-2 px-4.5", more && "py-2.5")}>
        {adds && (
          <Add
            id={`${id}-add`}
            use={use}
            list={placed}
            add={async (to) => {
              const order = [...list, to]
              // The field goes away with the last one there is room for.
              if (order.length === mostModels)
                next.current = { list: names(order), id: `${id}-${list.length}-out` }
              await add.mutateAsync(to)
              setTold(m.list_added({ model: named(to).label }))
            }}
          />
        )}
        {full && (
          <p className="remark text-muted-foreground">{m.list_full({ count: mostModels })}</p>
        )}
        {set.error && <Why reason={reason(set.error) ?? { text: m.models_failed() }} />}
        <output className="sr-only">{told}</output>
      </div>
    </>
  )
}

/** Chooses one more for a list, from all that can do what it is for. */
function Add({
  id,
  use,
  list,
  add,
}: {
  id: string
  use: Use
  list: Target[]
  add(to: Target): Promise<unknown>
}) {
  const providers = useConnected(use)
  const offers = useOffers(providers, use === "draw")
  const nobody =
    use === "search"
      ? offers.every((o) => o.data && !o.data.some((i) => i.searches)) && m.models_search_nobody()
      : use === "draw"
        ? offers.every((o) => o.data?.length === 0) && m.models_draw_nobody()
        : use === "hearing" &&
          !providers.some((p) => transcriber(p) || isCompatible(p)) &&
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
              return its ? [model(from, its)] : isCompatible(from) ? undefined : []
            }
          : undefined
      }
      label={<label htmlFor={id}>{m.list_add()}</label>}
    />
  )
}

/** The providers that are connected, or those of them that there is something of for a use. */
const useConnected = (use?: Use) =>
  useModels()
    .data?.providers.filter((p) => p.connected && (use !== "draw" || canDraw(p.id)))
    .map((p) => p.id) ?? []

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
  const choose = useChange(async (to: Model) =>
    save(to.id ? { provider: to.provider, model: to.id } : undefined),
  )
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
  const now = choose.isPending ? choose.variables : chosen ? named(chosen) : none

  return (
    <>
      <div className="ui flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        {label}
        {providers.length > 0 && (
          <div className="flex min-w-0 items-center gap-2 max-md:w-full">
            <Combobox
              items={groups}
              value={now ?? null}
              // Emptying the field is how one starts to search, not a choice.
              onValueChange={(next: Model | null) => next && choose.mutate(next)}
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
                className="w-72 min-w-0 max-md:h-11 max-md:flex-1"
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
                    <ComboboxGroup key={group.value} items={group.items}>
                      {group.value && <ComboboxLabel>{providerName(group.value)}</ComboboxLabel>}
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
      {choose.isPending && isCompatible(choose.variables.provider) && (
        <output className="caption text-muted-foreground">
          {m.models_trying({ model: choose.variables.label })}
        </output>
      )}
      {choose.error && <Why reason={reason(choose.error) ?? { text: m.models_failed() }} />}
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
