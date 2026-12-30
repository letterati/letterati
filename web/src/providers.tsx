import { Code, ConnectError } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { cn } from "cn"
import { ExternalLink } from "lucide-react"
import { type SubmitEvent, useEffect, useId, useRef, useState } from "react"

import { useAgents } from "@/lib/agents"
import {
  type Api,
  api,
  apis,
  briefly,
  isCompatible,
  isConnected,
  listOf,
  providerName,
  purpose,
  type Reason,
  reason,
  type Target,
  troubleOf,
  useChange,
  useModels,
  useOffers,
  usesOf,
  written,
} from "@/lib/models"
import { when } from "@/lib/when"
import { Actions, looking, Outside, Why } from "@/models"
import { Card } from "@/page"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type GetModelsResponse,
  ModelProblem_Kind,
  type Provider,
} from "@rpc/letterati/v1/models_pb"
import { Button, buttonVariants } from "@/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** Where each provider hands out its keys. */
const keyPages: Record<string, string> = {
  anthropic: "https://platform.claude.com/settings/keys",
  openai: "https://platform.openai.com/api-keys",
  gemini: "https://aistudio.google.com/apikey",
  openrouter: "https://openrouter.ai/settings/keys",
  vocu: "https://www.vocu.studio/apiKey",
}

/** Who has the models: how each is connected and billed, and what for. */
export function Providers() {
  const { data, error } = useModels(looking)
  return (
    <>
      {error && !data && <p className="ui text-stuck">{m.models_failed()}</p>}
      {data && (
        <Card>
          {data.providers.map((p) => (
            <ProviderRow key={p.id} provider={p} all={data} />
          ))}
          <NewCompatible />
        </Card>
      )}
    </>
  )
}

function ProviderRow({ provider, all }: { provider: Provider; all: GetModelsResponse }) {
  const [open, setOpen] = useState<"connect" | "disconnect">()
  const agents = useAgents()
  const { id, connected, compatible } = provider
  const name = providerName(id)
  const chatgpt = id === "chatgpt"
  const uses = usesOf(id, all, agents ?? [])
  const speaking = speakingWith(id, agents ?? [])
  // A login that is refused is given anew where it is, so that the lists keep its models.
  const refused = connected && chatgpt && troubleOf(whole(id), all)?.kind === ModelProblem_Kind.AUTH
  const changes = compatible || (connected && !chatgpt) || refused
  const close = () => setOpen(undefined)
  return (
    <fieldset aria-label={name} className="min-w-0 border-t px-4.5 py-2 first-of-type:border-t-0">
      <div className="ui flex min-h-9 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div className={cn("min-w-0", changes && "max-md:basis-full")}>
          <div>{name}</div>
          <div className="remark grid text-pretty wrap-anywhere text-muted-foreground">
            <p>
              {chatgpt
                ? m.provider_by_login()
                : compatible
                  ? m.provider_by_address({ api: apis[provider.api as Api] })
                  : m.provider_by_key()}
            </p>
            {connected ? (
              <Standing provider={provider} all={all} />
            ) : (
              compatible && <p className="text-stuck">{m.compatible_lost()}</p>
            )}
            {(connected || uses.length + speaking.length > 0) && (
              <p>
                {uses.length + speaking.length > 0
                  ? m.provider_uses({ uses: inWords(uses, speaking) })
                  : m.provider_unused()}
              </p>
            )}
          </div>
        </div>
        {!open && (
          <div className={cn("flex gap-2", changes && "max-md:-ml-2.5")}>
            {changes && (
              <Button variant="ghost" className="max-md:h-11" onClick={() => setOpen("connect")}>
                {!connected
                  ? m.provider_connect()
                  : compatible
                    ? m.compatible_change()
                    : chatgpt
                      ? m.provider_login_again()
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
      {open === "disconnect" && <Disconnect id={id} all={all} close={close} />}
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

/** All of a provider's models at once. */
const whole = (provider: string) => ({ provider, model: "" })

/** Whether it does what it is connected for, and whose account that is. */
function Standing({
  provider: { id, account, baseUrl },
  all,
}: {
  provider: Provider
  all: GetModelsResponse
}) {
  const [offer] = useOffers([id])
  const trouble = troubleOf(whole(id), all)
  const failed = offer?.error && reason(offer.error)
  return (
    <>
      <p>
        {trouble ? (
          <span className={trouble.stuck ? "text-stuck" : "text-fault"}>
            {trouble.until
              ? m.list_until({ why: briefly(trouble.kind), time: when(trouble.until) })
              : briefly(trouble.kind)}
          </span>
        ) : failed ? (
          <span className="text-stuck">{failed.text}</span>
        ) : (
          <span className="text-done">{m.provider_connected()}</span>
        )}{" "}
        {account || baseUrl}
      </p>
      {!trouble && failed?.detail && <p>{failed.detail}</p>}
    </>
  )
}

/** What a provider is used for, in words. */
const inWords = (uses: ReturnType<typeof usesOf>, speaking: Agent[] = []) =>
  [
    ...uses.map(({ use, agent }) =>
      agent ? m.use_of({ use: purpose(use), name: agent.name }) : purpose(use),
    ),
    ...speaking.map(({ name }) => m.use_of({ use: m.use_speech(), name })),
  ].join(m.list_separator())

/** Who has a voice of a provider's. */
const speakingWith = (provider: string, agents: Agent[]) =>
  agents.filter(({ voices }) => voices.some((v) => v.provider === provider))

/** How much each model of a compatible provider takes that is in use, by default or
 * by an agent. Those that share a model share its length. */
function Lengths({ provider }: { provider: string }) {
  const id = useId()
  const { data } = useModels()
  const agents = useAgents()
  const used = (["chat", "outside"] as const)
    .flatMap((use) => [listOf(data, use), ...(agents ?? []).map((a) => a[use]?.models ?? [])])
    .flat()
    .flatMap((to) => (to.provider === provider ? [to.model] : []))
  if (used.length === 0) return null
  return (
    <div className="grid gap-1.5 pt-2 pb-1">
      <div id={id} className="label text-muted-foreground">
        {m.compatible_context()}
      </div>
      {[...new Set(used)].map((of) => (
        <Length key={of} provider={provider} model={of} what={id} note={`${id}-note`} />
      ))}
      <p id={`${id}-note`} className="remark text-muted-foreground">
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

/** Another server that speaks as OpenAI or Anthropic does. There may be any number. */
function NewCompatible() {
  const [open, setOpen] = useState(false)
  const close = () => setOpen(false)
  return (
    <fieldset aria-label={m.compatible_new()} className="min-w-0 border-t px-4.5 py-2">
      <div className="ui flex min-h-9 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div className="min-w-0">
          <div>{m.compatible_new()}</div>
          <div className="remark text-muted-foreground">{m.compatible_new_note()}</div>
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
  const [speaks, setSpeaks] = useState((provider?.api || "openai") as Api)
  const [sent, setSent] = useState(false)
  const change = useChange(
    () =>
      api.connectCompatible({
        id: provider?.id,
        api: speaks,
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
      {!provider && (
        <Field>
          <FieldLabel id={`${id}-api`}>{m.compatible_api()}</FieldLabel>
          <ToggleGroup
            aria-labelledby={`${id}-api`}
            aria-describedby={`${id}-api-note`}
            variant="outline"
            value={[speaks]}
            // Pressing the chosen one again would leave none.
            onValueChange={([next]) => next && setSpeaks(next as Api)}
          >
            {Object.entries(apis).map(([of, called]) => (
              <ToggleGroupItem key={of} value={of} className="max-md:h-11">
                {called}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
          <FieldDescription id={`${id}-api-note`}>{m.compatible_api_fixed()}</FieldDescription>
        </Field>
      )}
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
        <FieldDescription id={`${id}-url-note`}>
          {speaks === "anthropic" ? m.compatible_url_note_anthropic() : m.compatible_url_note()}
        </FieldDescription>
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

const names = (of: Agent[]) => of.map((a) => a.name).join(m.list_separator())

function Disconnect({ id, all, close }: { id: string; all: GetModelsResponse; close(): void }) {
  const change = useChange(() => api.disconnect({ provider: id }), id)
  const agents = useAgents() ?? []
  const uses = usesOf(id, all, agents)
  const speaking = speakingWith(id, agents)
  // One of the user's own does not come back once it is gone, and its models go with it.
  const goes = isCompatible(id)
  const its = (of: Target) => of.provider === id
  /** Whether no model of a list can be used then. */
  const silenced = (list: Target[]) =>
    list.some(its) && !list.some((of) => !its(of) && isConnected(of, all))
  const silent = agents.filter((a) => silenced(a.chat?.models ?? []))
  const back = silent.filter((a) => goes && a.chat!.models.every(its))
  const left = silent.filter((a) => !back.includes(a))
  return (
    <div className="grid gap-3 pt-2 pb-3">
      <div className="ui grid gap-1 text-pretty">
        <p>
          {goes
            ? m.compatible_disconnect()
            : id === "chatgpt"
              ? m.provider_disconnect_login()
              : m.provider_disconnect_key()}
        </p>
        {uses.length > 0 && (
          <p>{(goes ? m.provider_loses : m.provider_rests)({ uses: inWords(uses) })}</p>
        )}
        {speaking.length > 0 && <p>{m.voices_rest({ names: names(speaking) })}</p>}
        {silenced(listOf(all, "chat")) && <p>{m.provider_loses_last()}</p>}
        {left.length > 0 && <p>{m.provider_silences({ names: names(left) })}</p>}
        {back.length > 0 && <p>{m.provider_loses_own({ names: names(back) })}</p>}
      </div>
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
  // One that is refused is there already, and is as good as new once it is not.
  const connected =
    data?.providers.some((p) => p.id === "chatgpt" && p.connected) &&
    troubleOf(whole("chatgpt"), data)?.kind !== ModelProblem_Kind.AUTH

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
