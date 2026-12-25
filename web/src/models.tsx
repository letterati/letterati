import { Code, ConnectError } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { cn } from "cn"
import { ArrowDown, ArrowUp, ExternalLink, X } from "lucide-react"
import {
  type ReactNode,
  type SubmitEvent,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react"

import { setModel, setOutsideModel, setOwnBackups, useAgents } from "@/lib/agents"
import type { Draft } from "@/lib/draft"
import {
  api,
  briefly,
  chooseChat,
  chooseHearing,
  chooseOutside,
  chooseSearch,
  written,
  isCompatible,
  type Model,
  model,
  mostBackups,
  providerName,
  type Reason,
  reason,
  same,
  servesNow,
  setBackups,
  type Target,
  transcriber,
  troubleOf,
  useChange,
  useModels,
  useOffers,
} from "@/lib/models"
import { when } from "@/lib/when"
import { Card, Onward } from "@/page"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { GetModelsResponse, Provider } from "@rpc/letterati/v1/models_pb"
import { Button, buttonVariants } from "@/ui/button"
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
import { Field, FieldDescription, FieldError, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** Where each provider hands out its keys. */
const keyPages: Record<string, string> = {
  anthropic: "https://platform.claude.com/settings/keys",
  openai: "https://platform.openai.com/api-keys",
  gemini: "https://aistudio.google.com/apikey",
  openrouter: "https://openrouter.ai/settings/keys",
}

/** A model may get into trouble and out of it while one looks. */
const looking = { every: 10_000 }

export function ModelSettings() {
  const { data, error } = useModels(looking)
  const connected = data?.providers.some((p) => p.connected)
  return (
    <>
      {error && !data && <p className="ui text-stuck">{m.models_failed()}</p>}
      {data && (
        <div className="border bg-card">
          <div className="grid gap-3 border-b px-4.5 py-3">
            <DefaultModel />
            {connected && (
              <CommonBackups list={data.backups?.models ?? []} main={chatOf(data.usages)} />
            )}
            {connected && <OutsideModel />}
            {connected && <SearchModel />}
            {connected && <HearingModel />}
            <Offers />
          </div>
          {data.providers.map((p) => (
            <ProviderRow key={p.id} provider={p} />
          ))}
          <NewCompatible />
        </div>
      )}
    </>
  )
}

function DefaultModel() {
  const id = useId()
  return (
    <div className="grid gap-2">
      <ModelPicker
        id={id}
        label={<label htmlFor={id}>{m.models_default()}</label>}
        none={<span className="text-muted-foreground">{m.models_none()}</span>}
      />
    </div>
  )
}

const chatOf = (usages: GetModelsResponse["usages"]) => usages.find((u) => u.id === "chat")

/** The backups of all agents that have none of their own. */
function CommonBackups({ list, main }: { list: Target[]; main?: Target }) {
  return (
    <div className="grid gap-2">
      <State of={main} line={list} main={main} />
      <section aria-label={m.backups_title()} className="grid gap-2">
        <h2 className="ui flex min-h-8 items-center">{m.backups_title()}</h2>
        <Backups list={list} main={main} save={setBackups} />
      </section>
    </div>
  )
}

/** Whose backups an agent has: those of all, its own, or none. */
function AgentBackups({ agent, main }: { agent: Agent; main?: Target }) {
  const id = useId()
  const { data } = useModels()
  const named = useNamed()
  const common = data?.backups?.models ?? []
  const list = agent.backups?.models ?? []
  // A list of its own begins empty where there is nothing to begin it with, and
  // until something is in it that is the same as none.
  const [begun, setBegun] = useState(false)
  const set = useChange((to?: Target[]) => setOwnBackups(agent.id, to))
  const is = !agent.backups ? "same" : begun || list.length > 0 ? "own" : "none"

  function choose(to?: string) {
    // Pressing the chosen one again would leave none.
    if (!to || to === is || set.isPending) return
    setBegun(to === "own")
    if (to === "same") set.mutate(undefined)
    else if (to === "none") set.mutate([])
    else if (is === "same")
      set.mutate(common.map(({ provider, model: of }) => ({ provider, model: of })))
  }

  return (
    <div className="grid gap-2">
      <State of={main} line={agent.backups ? list : common} main={main} />
      <section aria-labelledby={id} className="grid gap-2">
        <div className="ui flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <h2 id={id} className="ui">
            {m.backups_title()}
          </h2>
          <ToggleGroup
            aria-labelledby={id}
            variant="outline"
            className="flex-wrap"
            value={[is]}
            onValueChange={([next]) => choose(next)}
          >
            <ToggleGroupItem value="same" className="max-md:h-11">
              {m.backups_same()}
            </ToggleGroupItem>
            <ToggleGroupItem value="own" className="max-md:h-11">
              {m.backups_own()}
            </ToggleGroupItem>
            <ToggleGroupItem value="none" className="max-md:h-11">
              {m.backups_none()}
            </ToggleGroupItem>
          </ToggleGroup>
        </div>
        {is === "same" && (
          <p className="caption wrap-anywhere text-muted-foreground">
            {common.map((of) => named(of).label).join(m.list_separator()) || m.agent_none()}
          </p>
        )}
        {is === "own" && (
          <Backups list={list} main={main} save={(to) => setOwnBackups(agent.id, to)} />
        )}
        {set.error && <Why reason={reason(set.error) ?? { text: m.models_failed() }} />}
      </section>
    </div>
  )
}

/** What there is to say of a model beside its name: that it is in trouble, or that
 * it is the one that answers now, unless that goes without saying. */
function State({ of, line, main }: { of?: Target; line: Target[]; main?: Target }) {
  const { data } = useModels()
  if (!data || !of) return null
  const trouble = troubleOf(of, data)
  if (trouble) {
    const why = briefly(trouble.kind)
    return (
      <p className={cn("caption", trouble.stuck ? "text-stuck" : "text-fault")}>
        {trouble.until ? m.backups_until({ why, time: when(trouble.until) }) : why}
      </p>
    )
  }
  if (same(of, main) || !same(of, servesNow(main ? [main, ...line] : line, data))) return null
  return <p className="caption text-done">{m.backups_now()}</p>
}

/** Tells one order of models from another. */
const names = (of: Target[]) => of.map((one) => model(one.provider, one.model).value).join("\n")

/** The models that are asked in place of another, in their order. */
function Backups({
  list,
  main,
  save,
}: {
  list: Target[]
  main?: Target
  save(list: Target[]): Promise<unknown>
}) {
  const id = useId()
  const named = useNamed()
  const set = useChange(save)
  const add = useChange((to: Target) => save([...list, to]))
  const [told, setTold] = useState("")
  // Where the hand goes on once the list is as it was asked to be. What it pressed
  // is moved or gone by then, and with that the focus would be lost.
  const next = useRef<{ list: string; id: string }>(undefined)
  const shown = set.isPending ? set.variables : list
  useLayoutEffect(() => {
    if (next.current?.list !== names(shown)) return
    document.getElementById(next.current.id)?.focus()
    next.current = undefined
  })
  // One change at a time: each is made to what the one before it left.
  const busy = set.isPending || add.isPending

  function move(at: number, by: 1 | -1) {
    const to = at + by
    if (busy || to < 0 || to >= list.length) return
    const moved = list.with(at, list[to]!).with(to, list[at]!)
    // At the end of its way only the way back is left.
    const back = to === 0 ? "down" : to === list.length - 1 ? "up" : undefined
    next.current = { list: names(moved), id: `${id}-${to}-${back ?? (by < 0 ? "up" : "down")}` }
    set.mutate(moved, {
      onSuccess: () =>
        setTold(
          m.backups_moved({
            model: named(list[at]!).label,
            place: to + 1,
            count: list.length,
          }),
        ),
    })
  }

  function remove(at: number) {
    if (busy) return
    const rest = list.toSpliced(at, 1)
    const after = Math.min(at, rest.length - 1)
    next.current = { list: names(rest), id: after < 0 ? `${id}-add` : `${id}-${after}-out` }
    set.mutate(rest, {
      onSuccess: () => setTold(m.backups_removed({ model: named(list[at]!).label })),
    })
  }

  return (
    <div className="grid gap-2">
      <p className="caption text-pretty text-muted-foreground">{m.backups_note()}</p>
      {shown.length > 0 && (
        <ol className="grid border-y">
          {shown.map((of, i) => {
            const { label, value } = named(of)
            const button = (does: "up" | "down" | "out") => ({
              id: `${id}-${i}-${does}`,
              variant: "ghost" as const,
              size: "icon" as const,
              className: "text-muted-foreground max-md:size-11",
            })
            return (
              <li key={value} className="flex items-center gap-3 border-t py-1.5 first:border-t-0">
                <span className="caption w-4 shrink-0 text-muted-foreground tabular-nums">
                  {i + 1}
                </span>
                <div className="min-w-0 flex-1">
                  <p className="ui wrap-anywhere">{label}</p>
                  <div className="flex flex-wrap gap-x-3">
                    <p className="caption text-muted-foreground">{providerName(of.provider)}</p>
                    {same(of, main) ? (
                      <p className="caption text-muted-foreground">{m.backups_main()}</p>
                    ) : (
                      <State of={of} line={shown} main={main} />
                    )}
                  </div>
                </div>
                <div className="flex shrink-0">
                  <Button
                    {...button("up")}
                    aria-label={m.backups_up({ model: label })}
                    disabled={i === 0}
                    onClick={() => move(i, -1)}
                  >
                    <ArrowUp />
                  </Button>
                  <Button
                    {...button("down")}
                    aria-label={m.backups_down({ model: label })}
                    disabled={i === shown.length - 1}
                    onClick={() => move(i, 1)}
                  >
                    <ArrowDown />
                  </Button>
                  <Button
                    {...button("out")}
                    aria-label={m.backups_out({ model: label })}
                    onClick={() => remove(i)}
                  >
                    <X />
                  </Button>
                </div>
              </li>
            )
          })}
        </ol>
      )}
      {shown.length < mostBackups && (
        <ModelPicker
          id={`${id}-add`}
          own={{
            choose: async (to) => {
              if (!to) return
              const all = [...list, to]
              // The field goes away with the last one there is room for.
              if (all.length === mostBackups)
                next.current = { list: names(all), id: `${id}-${list.length}-out` }
              await add.mutateAsync(to)
            },
          }}
          unset={false}
          only={(to) => !same(target(to), main) && !shown.some((of) => same(of, target(to)))}
          label={<label htmlFor={`${id}-add`}>{m.backups_add()}</label>}
        />
      )}
      {set.error && <Why reason={reason(set.error) ?? { text: m.models_failed() }} />}
      <output className="sr-only">{told}</output>
    </div>
  )
}

const target = ({ provider, id }: Model): Target => ({ provider, model: id })

/** The model an agent talks with: the default, unless it has one of its own. */
export function AgentModel({ agent }: { agent: Agent }) {
  const id = useId()
  const { data, error } = useModels(looking)
  if (data?.providers.every((p) => !p.connected))
    return (
      <Card>
        <Onward to="/admin/models" label={m.models_model()}>
          {m.models_none()}
        </Onward>
      </Card>
    )
  return (
    <Card>
      <div className="grid gap-2 px-4.5 py-2.5">
        <ModelPicker
          id={id}
          own={{ model: agent.model, choose: (to) => setModel(agent.id, to) }}
          label={<label htmlFor={id}>{m.models_model()}</label>}
        />
        {data && <AgentBackups agent={agent} main={agent.model ?? chatOf(data.usages)} />}
        {data && <OutsideModel agent={agent} />}
        {error && !data && <Why reason={{ text: m.models_failed() }} />}
        <Offers />
      </div>
    </Card>
  )
}

/** Chooses the model for private chats with others: that of all agents, or an agent's
 * own. */
function OutsideModel({ agent }: { agent?: Agent }) {
  const id = useId()
  const { data } = useModels()
  const named = useNamed()
  const chosen = data?.usages.find((u) => u.id === "outside")
  const otherwise = m.models_outside_same()
  return (
    <div className="grid gap-2">
      <ModelPicker
        id={id}
        own={
          agent
            ? { model: agent.outsideModel, choose: (to) => setOutsideModel(agent.id, to) }
            : { model: chosen, choose: chooseOutside }
        }
        unset={agent && chosen ? m.models_default_is({ model: named(chosen).label }) : otherwise}
        label={<label htmlFor={id}>{m.models_outside()}</label>}
      />
      {!agent && <p className="caption text-muted-foreground">{m.models_outside_note()}</p>}
    </div>
  )
}

/** Chooses what searches the web for all agents. */
function SearchModel() {
  const id = useId()
  const { data } = useModels()
  const offers = useOffers(useConnected())
  const chosen = data?.usages.find((u) => u.id === "search")
  const nobody = offers.every((o) => o.data && !o.data.some((i) => i.searches))
  if (nobody)
    return (
      <div className="ui flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-1">
        {m.models_search()}
        <span className="caption text-muted-foreground">{m.models_search_nobody()}</span>
      </div>
    )
  return (
    <div className="grid gap-2">
      <ModelPicker
        id={id}
        own={{ model: chosen, choose: chooseSearch }}
        unset={m.models_search_own()}
        only={(to) => to.searches}
        label={<label htmlFor={id}>{m.models_search()}</label>}
      />
      <p className="caption text-muted-foreground">
        {m.models_search_note()} {!chosen && m.models_search_which()}
      </p>
    </div>
  )
}

/** Chooses what turns the user's recordings into words. */
function HearingModel() {
  const id = useId()
  const { data } = useModels()
  const providers = useConnected()
  const chosen = data?.usages.find((u) => u.id === "hearing")
  if (!providers.some((p) => transcriber(p) || isCompatible(p)))
    return (
      <div className="ui flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-1">
        {m.models_hearing()}
        <span className="caption text-muted-foreground">{m.models_hearing_nobody()}</span>
      </div>
    )
  return (
    <div className="grid gap-2">
      <ModelPicker
        id={id}
        own={{ model: chosen, choose: chooseHearing }}
        unset={m.models_hearing_none()}
        instead={(from) => {
          const its = transcriber(from)
          return its ? [model(from, its)] : isCompatible(from) ? undefined : []
        }}
        label={<label htmlFor={id}>{m.models_hearing()}</label>}
      />
      <p className="caption text-muted-foreground">
        {chosen
          ? m.models_hearing_note({ provider: providerName(chosen.provider) })
          : m.models_hearing_off()}
      </p>
    </div>
  )
}

const useConnected = () =>
  useModels()
    .data?.providers.filter((p) => p.connected)
    .map((p) => p.id) ?? []

/** What a model is called, as far as its provider says. */
function useNamed() {
  const offers = useOffers(useConnected())
  return (to: Target) =>
    offers.find((o) => o.provider === to.provider)?.data?.find((o) => o.id === to.model) ??
    model(to.provider, to.model)
}

/** Says which of the providers did not tell what they have, or have no list. */
export function Offers() {
  return useOffers(useConnected()).map((o) => {
    if (o.data?.length === 0 && isCompatible(o.provider))
      return (
        <p key={o.provider} className="caption text-muted-foreground">
          {m.models_unlisted({ provider: providerName(o.provider) })}
        </p>
      )
    const why = o.error && reason(o.error)
    return why && <Why key={o.provider} reason={why} />
  })
}

/** Chooses a model from all that is connected: the default to talk with, or what
 * `own` is about. */
export function ModelPicker({
  id,
  own,
  unset: without,
  only,
  instead,
  label,
  none,
  children,
}: {
  id: string
  /** Chooses one agent's instead, or the one that searches. The first there is to
   * choose is then to have none of its own, and so the default. */
  own?: { model?: Draft["model"]; choose(model: Draft["model"]): unknown }
  /** What that first one is called, where it is not the default; false where there is
   * none, as what is chosen is added to others. */
  unset?: string | false
  /** Which there are to choose. */
  only?(model: Model): boolean
  /** Which a provider has for this, where that is not what it lists. */
  instead?(provider: string): Model[] | undefined
  label: ReactNode
  /** In its place while nothing is connected. */
  none?: ReactNode
  /** Stands behind it. */
  children?: ReactNode
}) {
  const { data } = useModels()
  const providers = useConnected()
  const offers = useOffers(providers)
  // What stands in the field while one searches. Were it left to the field, that
  // would go back to what is chosen as soon as what was typed adds to the list.
  const [text, setText] = useState<string>()
  const typed = text?.trim()
  const choose = useChange(async (to: Model) =>
    own ? own.choose(to.id ? { provider: to.provider, model: to.id } : undefined) : chooseChat(to),
  )

  const nameOf = useNamed()
  const named = (to?: Target) => to && nameOf(to)
  const byDefault = named(data && chatOf(data.usages))
  const unset =
    without === false
      ? undefined
      : model(
          "",
          "",
          without ??
            (byDefault ? m.models_default_is({ model: byDefault.label }) : m.models_default_none()),
        )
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
  if (own && unset) groups.unshift({ value: "", items: [unset] })
  const now = choose.isPending ? choose.variables : own ? (named(own.model) ?? unset) : byDefault

  return (
    <>
      <div className="ui flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        {label}
        {providers.length === 0 ? (
          none
        ) : (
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

function ProviderRow({ provider }: { provider: Provider }) {
  const [open, setOpen] = useState<"connect" | "disconnect">()
  const { id, connected, account, baseUrl, compatible } = provider
  const name = providerName(id)
  const chatgpt = id === "chatgpt"
  const close = () => setOpen(undefined)
  return (
    <fieldset aria-label={name} className="min-w-0 border-t px-4.5 py-2 first-of-type:border-t-0">
      <div className="ui flex min-h-9 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div className="min-w-0">
          <div>{name}</div>
          <div className="caption break-all text-muted-foreground">
            {connected ? (
              <>
                <span className="text-done">{m.provider_connected()}</span> {account || baseUrl}
              </>
            ) : compatible ? (
              m.compatible_lost()
            ) : chatgpt ? (
              m.provider_subscription()
            ) : (
              m.provider_paid()
            )}
          </div>
        </div>
        {!open && (
          <div className="flex gap-2">
            {(compatible || (connected && !chatgpt)) && (
              <Button variant="ghost" className="max-md:h-11" onClick={() => setOpen("connect")}>
                {!connected
                  ? m.provider_connect()
                  : compatible
                    ? m.compatible_change()
                    : m.provider_change()}
              </Button>
            )}
            <Button
              variant="outline"
              className="max-md:h-11"
              onClick={() => setOpen(connected || compatible ? "disconnect" : "connect")}
            >
              {connected || compatible ? m.provider_disconnect() : m.provider_connect()}
            </Button>
          </div>
        )}
      </div>
      {compatible && <Lengths provider={id} />}
      {open === "disconnect" && <Disconnect id={id} close={close} />}
      {open === "connect" &&
        (compatible ? (
          <Compatible provider={provider} close={close} />
        ) : chatgpt ? (
          <ChatGPT close={close} />
        ) : (
          <Key provider={provider} close={close} />
        ))}
    </fieldset>
  )
}

/** How much each model of a compatible provider takes that is in use, by default or
 * by an agent, or as a backup. Those that share a model share its length. */
function Lengths({ provider }: { provider: string }) {
  const id = useId()
  const { data } = useModels()
  const used = [
    data && chatOf(data.usages),
    data?.usages.find((u) => u.id === "outside"),
    ...(data?.backups?.models ?? []),
    ...(useAgents() ?? []).flatMap((a) => [a.model, a.outsideModel, ...(a.backups?.models ?? [])]),
  ].flatMap((to) => (to?.provider === provider ? [to.model] : []))
  if (used.length === 0) return null
  return (
    <div className="grid gap-1.5 pt-2 pb-1">
      <div id={id} className="label text-muted-foreground">
        {m.compatible_context()}
      </div>
      {[...new Set(used)].map((of) => (
        <Length key={of} provider={provider} model={of} what={id} note={`${id}-note`} />
      ))}
      <p id={`${id}-note`} className="caption text-muted-foreground">
        {m.compatible_context_note()}
      </p>
    </div>
  )
}

/** One of them. It is kept as soon as one is done with the field. */
function Length({
  provider,
  model: of,
  what,
  note,
}: {
  provider: string
  model: string
  /** The ids of what says that this is a length, and what it means. */
  what: string
  note: string
}) {
  const id = useId()
  const { data } = useModels()
  const { listed = 0, said = 0 } =
    data?.lengths.find((l) => l.provider === provider && l.model === of) ?? {}
  const least = data?.smallestContext ?? 0
  const kept = said ? `${said}` : ""
  // What is typed and not kept yet.
  const [typed, setTyped] = useState<string>()
  const [small, setSmall] = useState(false)
  const save = useChange((to: string) =>
    api.setModelLength({ provider, model: of, said: Number(to) }),
  )

  function done() {
    if (typed === undefined || (save.isPending && save.variables === typed)) return
    if (typed === kept) return setTyped(undefined)
    const little = !!typed && Number(typed) < least
    setSmall(little)
    if (!little)
      save.mutate(typed, {
        // One may have typed on meanwhile.
        onSuccess: () => setTyped((now) => (now === typed ? undefined : now)),
      })
  }

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        done()
      }}
      className="grid gap-1"
    >
      <div className="flex items-center justify-between gap-4">
        <label id={`${id}-model`} htmlFor={id} className="ui min-w-0 break-all">
          {of}
        </label>
        <Input
          id={id}
          inputMode="numeric"
          autoComplete="off"
          placeholder={listed ? written(listed) : undefined}
          value={typed ?? kept}
          onChange={(e) => {
            setTyped(e.target.value.replace(/\D/g, "").slice(0, 8))
            setSmall(false)
            save.reset()
          }}
          onBlur={done}
          aria-labelledby={`${what} ${id}-model`}
          aria-invalid={small || undefined}
          aria-describedby={note}
          className="code w-36 shrink-0 max-md:h-11"
        />
      </div>
      {small && <FieldError>{m.compatible_context_small({ least: written(least) })}</FieldError>}
      {save.error && <Why reason={reason(save.error) ?? { text: m.models_failed() }} />}
    </form>
  )
}

/** Another server that speaks as OpenAI does. There may be any number. */
function NewCompatible() {
  const [open, setOpen] = useState(false)
  const close = () => setOpen(false)
  return (
    <fieldset aria-label={m.compatible_new()} className="min-w-0 border-t px-4.5 py-2">
      <div className="ui flex min-h-9 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div className="min-w-0">
          <div>{m.compatible_new()}</div>
          <div className="caption text-muted-foreground">{m.compatible_new_note()}</div>
        </div>
        {!open && (
          <Button variant="outline" className="max-md:h-11" onClick={() => setOpen(true)}>
            {m.provider_connect()}
          </Button>
        )}
      </div>
      {open && <Compatible close={close} />}
    </fieldset>
  )
}

/** Asks where such a server is, or changes what was said about one. */
export function Compatible({
  provider,
  close,
  connected = close,
}: {
  provider?: Provider
  close(): void
  connected?(): void
}) {
  const id = useId()
  const form = useRef<HTMLFormElement>(null)
  const [name, setName] = useState(provider?.name ?? "")
  const [baseUrl, setBaseUrl] = useState(provider?.baseUrl ?? "")
  const [key, setKey] = useState("")
  const [sent, setSent] = useState(false)
  const change = useChange(
    () =>
      api.connectCompatible({
        id: provider?.id,
        name,
        baseUrl,
        key: provider?.connected && !key.trim() ? undefined : key,
      }),
    provider?.id,
  )
  const why = change.error && reason(change.error)
  // The page has looked at the rest, so this is all the core still refuses.
  const badUrl =
    !!change.error && !why && ConnectError.from(change.error).code === Code.InvalidArgument
  const unnamed = sent && !name.trim()

  useEffect(() => form.current?.querySelector("input")?.focus(), [])

  function submit(event: SubmitEvent) {
    event.preventDefault()
    setSent(true)
    if (name.trim()) change.mutate(undefined, { onSuccess: connected })
  }

  return (
    <form ref={form} onSubmit={submit} className="grid gap-4 pt-2 pb-3">
      <Field data-invalid={unnamed || undefined}>
        <FieldLabel htmlFor={`${id}-name`}>{m.compatible_name()}</FieldLabel>
        <Input
          id={`${id}-name`}
          autoComplete="off"
          maxLength={60}
          placeholder={m.compatible_name_example()}
          value={name}
          onChange={(e) => setName(e.target.value)}
          aria-invalid={unnamed || undefined}
          className="max-md:h-11"
        />
        {unnamed && <FieldError>{m.compatible_name_missing()}</FieldError>}
      </Field>
      <Field data-invalid={badUrl || undefined}>
        <FieldLabel htmlFor={`${id}-url`}>{m.compatible_url()}</FieldLabel>
        <Input
          id={`${id}-url`}
          inputMode="url"
          autoComplete="off"
          spellCheck={false}
          value={baseUrl}
          onChange={(e) => setBaseUrl(e.target.value)}
          aria-invalid={badUrl || undefined}
          aria-describedby={`${id}-url-note`}
          className="code max-md:h-11"
        />
        {badUrl && <FieldError>{m.key_url_wrong()}</FieldError>}
        <FieldDescription id={`${id}-url-note`}>{m.compatible_url_note()}</FieldDescription>
      </Field>
      <Field>
        <FieldLabel htmlFor={`${id}-key`}>{m.compatible_key()}</FieldLabel>
        <Input
          id={`${id}-key`}
          type="password"
          autoComplete="off"
          value={key}
          onChange={(e) => setKey(e.target.value)}
          aria-describedby={provider?.connected ? `${id}-key-note` : undefined}
          className="code max-md:h-11"
        />
        {provider?.connected && (
          <FieldDescription id={`${id}-key-note`}>{m.compatible_key_kept()}</FieldDescription>
        )}
      </Field>
      {change.error && !badUrl && <Why reason={why ?? { text: m.models_failed() }} />}
      <Actions>
        <Button type="submit" className="max-md:h-11" disabled={change.isPending}>
          {change.isPending
            ? m.compatible_checking()
            : provider?.connected
              ? m.compatible_save()
              : m.provider_connect()}
        </Button>
        <Button variant="ghost" className="max-md:h-11" onClick={close}>
          {m.provider_not_now()}
        </Button>
      </Actions>
    </form>
  )
}

function Disconnect({ id, close }: { id: string; close(): void }) {
  const change = useChange(() => api.disconnect({ provider: id }), id)
  return (
    <div className="grid gap-3 pt-2 pb-3">
      <p className="ui">
        {isCompatible(id)
          ? m.compatible_disconnect()
          : id === "chatgpt"
            ? m.provider_disconnect_login()
            : m.provider_disconnect_key()}
      </p>
      {change.error && <Why reason={{ text: m.models_failed() }} />}
      <Actions>
        <Button
          variant="destructive"
          className="max-md:h-11"
          disabled={change.isPending}
          onClick={() => change.mutate(undefined, { onSuccess: close })}
        >
          {m.provider_disconnect_yes({ provider: providerName(id) })}
        </Button>
        <Button variant="ghost" className="max-md:h-11" onClick={close}>
          {m.provider_keep()}
        </Button>
      </Actions>
    </div>
  )
}

/** Asks for an API key. The provider may change while it is typed. */
export function Key({
  provider,
  close,
  connected = close,
  onKey,
  brief = false,
}: {
  provider: Provider
  close(): void
  connected?(): void
  onKey?(key: string): void
  /** The address is out of the way until it is asked for. */
  brief?: boolean
}) {
  const id = useId()
  const field = useRef<HTMLInputElement>(null)
  const [key, setKey] = useState("")
  const [typedUrl, setBaseUrl] = useState<string>()
  const [addressed, setAddressed] = useState(!brief || !!provider.baseUrl)
  const baseUrl = typedUrl ?? provider.baseUrl
  const change = useChange(() => api.connect({ provider: provider.id, key, baseUrl }), provider.id)
  const why = change.error && reason(change.error)
  // The one other thing the core refuses is an address that cannot be one.
  const badUrl =
    !!change.error && !why && ConnectError.from(change.error).code === Code.InvalidArgument

  useEffect(() => field.current?.focus(), [])

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (!key.trim()) return field.current?.focus()
    change.mutate(undefined, { onSuccess: connected })
  }

  return (
    <form onSubmit={submit} className="grid gap-4 pt-2 pb-3">
      <Field>
        <div className="flex items-baseline justify-between gap-4">
          <FieldLabel htmlFor={`${id}-key`}>{m.key_label()}</FieldLabel>
          <Outside href={keyPages[provider.id]!}>{m.key_get()}</Outside>
        </div>
        <Input
          ref={field}
          id={`${id}-key`}
          type="password"
          autoComplete="off"
          value={key}
          onChange={(e) => {
            setKey(e.target.value)
            onKey?.(e.target.value.trim())
          }}
          className="code max-md:h-11"
        />
      </Field>
      {addressed && (
        <Field data-invalid={badUrl || undefined}>
          <FieldLabel htmlFor={`${id}-url`}>{m.key_url()}</FieldLabel>
          <Input
            id={`${id}-url`}
            inputMode="url"
            autoComplete="off"
            spellCheck={false}
            value={baseUrl}
            onChange={(e) => setBaseUrl(e.target.value)}
            aria-invalid={badUrl || undefined}
            aria-describedby={`${id}-url-note`}
            className="code max-md:h-11"
          />
          {badUrl && <FieldError>{m.key_url_wrong()}</FieldError>}
          <FieldDescription id={`${id}-url-note`}>{m.key_url_note()}</FieldDescription>
        </Field>
      )}
      {change.error && !badUrl && <Why reason={why ?? { text: m.models_failed() }} />}
      <Actions>
        <Button type="submit" className="max-md:h-11" disabled={change.isPending}>
          {change.isPending ? m.key_checking() : m.provider_connect()}
        </Button>
        <Button variant="ghost" className="max-md:h-11" onClick={close}>
          {m.provider_not_now()}
        </Button>
        {!addressed && (
          <Button
            variant="ghost"
            className="text-muted-foreground max-md:h-11"
            onClick={() => setAddressed(true)}
          >
            {m.key_url_other()}
          </Button>
        )}
      </Actions>
    </form>
  )
}

/** The owner agrees on ChatGPT's own page. From there the browser goes to the
 * core, if the core is on the same machine; this page hears of it by asking.
 * If it is not, that address leads nowhere and is pasted here instead. */
export function ChatGPT({ close, connected: done = close }: { close(): void; connected?(): void }) {
  const id = useId()
  const [gone, setGone] = useState(false)
  const [address, setAddress] = useState("")
  const { data } = useModels({ every: gone ? 2_000 : undefined })
  const start = useQuery({
    queryKey: ["chatgpt-login", id],
    queryFn: ({ signal }) => api.startChatGPTLogin({}, { signal }),
    // The page it leads to is good for a quarter of an hour.
    refetchInterval: gone ? false : 10 * 60_000,
    refetchOnWindowFocus: false,
    gcTime: 0,
  })
  const finish = useChange(() => api.finishChatGPTLogin({ callbackUrl: address }), "chatgpt")
  const connected = data?.providers.some((p) => p.id === "chatgpt" && p.connected)

  useEffect(() => {
    if (connected) done()
  }, [connected, done])

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (address.trim()) finish.mutate(undefined)
  }

  return (
    <div className="grid gap-4 pt-2 pb-3">
      <p className="ui">{m.chatgpt_note()}</p>
      {start.error && <Why reason={{ text: m.models_failed() }} />}
      <Actions>
        {start.data && (
          <a
            href={start.data.authorizeUrl}
            target="_blank"
            rel="noreferrer"
            onClick={() => setGone(true)}
            className={buttonVariants({
              variant: gone ? "outline" : "default",
              className: "max-md:h-11",
            })}
          >
            {m.chatgpt_open()}
            <ExternalLink />
          </a>
        )}
        <Button variant="ghost" className="max-md:h-11" onClick={close}>
          {m.provider_not_now()}
        </Button>
      </Actions>
      {gone && (
        <form onSubmit={submit} className="grid gap-4">
          <Field data-invalid={finish.error ? true : undefined}>
            <FieldLabel htmlFor={id}>{m.chatgpt_address()}</FieldLabel>
            <div className="flex gap-2">
              <Input
                id={id}
                value={address}
                onChange={(e) => {
                  setAddress(e.target.value)
                  finish.reset()
                }}
                autoComplete="off"
                spellCheck={false}
                aria-invalid={finish.error ? true : undefined}
                aria-describedby={`${id}-note`}
                placeholder="http://127.0.0.1:…"
                className="code max-md:h-11"
              />
              <Button
                type="submit"
                variant="outline"
                className="max-md:h-11"
                disabled={finish.isPending}
              >
                {m.chatgpt_finish()}
              </Button>
            </div>
            <FieldDescription id={`${id}-note`}>{m.chatgpt_address_note()}</FieldDescription>
          </Field>
          {finish.error && <Why reason={reason(finish.error) ?? loginReason(finish.error)} />}
        </form>
      )}
    </div>
  )
}

function loginReason(error: unknown): Reason {
  const text = {
    [Code.InvalidArgument]: m.chatgpt_wrong_address,
    [Code.FailedPrecondition]: m.chatgpt_expired,
    [Code.PermissionDenied]: m.chatgpt_denied,
  }[ConnectError.from(error).code as number]
  return { text: (text ?? m.models_failed)() }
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
      {detail && <p className="caption break-words text-muted-foreground">{detail}</p>}
    </div>
  )
}
