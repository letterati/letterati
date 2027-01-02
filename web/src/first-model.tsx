import {
  type ReactNode,
  type RefObject,
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
} from "react"

import { Head, Row } from "@/first-row"
import type { Draft } from "@/lib/draft"
import {
  chooseChat,
  chooseFirst,
  firstOf,
  listOf,
  modelProviders,
  providerName,
  type Reason,
  type Target,
  troubleOf,
  tryModel,
  useModels,
  whole,
} from "@/lib/models"
import { providerMarks } from "@/marks"
import { ModelPicker, Offers, useNamed, Why } from "@/models"
import { m } from "@/paraglide/messages"
import { ChatGPT, Compatible, Key } from "@/providers"
import { Button } from "@/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

export interface OwnModel {
  /** Whether the agent may have a model of its own; what is chosen is everyone's
   * otherwise. */
  allowed: boolean
  model?: Draft["model"]
  /** There is a model to wake the agent with. */
  ready: boolean
  /** The core has said which there are. */
  known: boolean
}

/** The model a letter goes with, as far as it still can: its provider may be
 * gone since it was chosen. */
export function useOwnModel(chosen: Draft["model"], allowed: boolean): OwnModel {
  const { data } = useModels()
  const there = !!chosen && modelProviders(data).includes(chosen.provider)
  const model = allowed && there ? chosen : undefined
  return { allowed, model, ready: !!model || !!firstOf(data), known: !!data }
}

/** What an agent without a model of its own has. */
export function useByDefault() {
  const { data } = useModels()
  const named = useNamed()
  const first = firstOf(data)
  if (first) return m.models_default_is({ model: named(first).label })
  return listOf(data, "chat").length > 0
    ? m.models_default_is({ model: m.why_not_connected() })
    : m.models_default_none()
}

/** Connects a provider to use it, whatever was used before. */
export function useConnecting(
  box: RefObject<HTMLElement | null>,
  choose: (model: Target) => unknown,
) {
  const { data } = useModels()
  const some = modelProviders(data).length > 0
  const [open, setOpen] = useState(false)
  const [naming, setNaming] = useState(false)
  // It stays until the form says it is done: that is after the core has said so, and a form
  // that is gone by then says nothing any more.
  if (data && !some && !open) setOpen(true)
  const chooses = useRef(choose)
  useEffect(() => {
    chooses.current = choose
  })
  useEffect(() => {
    if (naming && some) box.current?.querySelector("input")?.focus()
  }, [naming, some, box])
  return {
    /** Nothing is connected yet, or another is to be. */
    open,
    start() {
      setOpen(true)
      setNaming(false)
    },
    stop: () => setOpen(false),
    connected: useCallback((provider: string) => {
      setOpen(false)
      // Should it not answer now, the picker still shows what is used.
      chooseFirst(provider, (to) => chooses.current(to)).catch(() => {})
    }, []),
    /** A compatible server suggests nothing, and may not even say what it has: the model
     * is for the user to name, in the field that is there from then on. */
    named() {
      setOpen(false)
      setNaming(true)
    },
  }
}

/** What an agent thinks with. With nothing connected yet that comes first, in place. */
export function ModelRow({
  own,
  choose,
  wanted,
  trouble,
  children,
}: {
  own: OwnModel
  /** Chooses one for this agent alone; the default without any. */
  choose(model: Draft["model"]): void
  /** The letter cannot go without one. */
  wanted?: boolean
  /** Why the letter came back. */
  trouble?: Reason
  /** Stands behind the model. */
  children?: ReactNode
}) {
  const id = useId()
  const box = useRef<HTMLElement>(null)
  const { data, error } = useModels()
  const { allowed, ready } = own
  const byDefault = useByDefault()
  const wants = !!trouble || (!!wanted && !ready)
  const some = modelProviders(data).length > 0
  const connecting = useConnecting(box, allowed ? choose : chooseChat)

  useEffect(() => {
    if (wanted && !ready) box.current?.querySelector("button")?.focus()
  }, [wanted, ready])

  // The letter may fill the screen, and why it came back stands below it.
  const returned = !!trouble
  useEffect(() => {
    if (returned) box.current?.scrollIntoView({ block: "nearest" })
  }, [returned])

  const label = (
    <span className="grid gap-0.5">
      {some ? (
        <label htmlFor={id} className={wants ? "text-waiting" : ""}>
          {m.models_model()}
        </label>
      ) : (
        <span className={wants ? "text-waiting" : ""}>{m.models_model()}</span>
      )}
      {wanted && !ready && <span className="remark text-waiting">{m.first_model_wanted()}</span>}
    </span>
  )
  return (
    <Row label={m.models_model()} ref={box}>
      {trouble && <Why reason={trouble} />}
      {error && !data && <p className="ui text-stuck">{m.models_failed()}</p>}
      {some ? (
        <ModelPicker
          id={id}
          chosen={allowed ? own.model : firstOf(data)}
          unset={allowed ? byDefault : undefined}
          choose={async (to) => {
            if (!allowed) return to && chooseChat(to)
            if (to) await tryModel(to)
            choose(to)
          }}
          more={{ label: m.first_other_model(), open: connecting.start }}
          label={label}
        >
          {children}
        </ModelPicker>
      ) : (
        <Head label={label} />
      )}
      <Offers />
      {some && connecting.open && (
        <Head label={m.first_other_model()}>
          <Button variant="ghost" className="max-md:h-11" onClick={connecting.stop}>
            {m.provider_not_now()}
          </Button>
        </Head>
      )}
      {connecting.open && <Connect connected={connecting.connected} named={connecting.named} />}
    </Row>
  )
}

/** The longer beginnings come first: OpenAI's is part of two others. */
const beginnings = [
  ["sk-ant-", "anthropic"],
  ["sk-or-", "openrouter"],
  ["AIza", "gemini"],
  ["sk-", "openai"],
] as const

/** Who has models, side by side, and below them what the chosen one asks for. */
export function Connect({
  connected,
  named,
}: {
  connected(provider: string): void
  /** One that is compatible is connected, under a name of its own. */
  named(): void
}) {
  const { data } = useModels()
  const [whose, setWhose] = useState<string>()
  // One that is in trouble may have to be connected anew.
  const all =
    data?.providers.filter(
      (p) =>
        !p.compatible && !p.onlySpeaks && (p.id === whose || troubleOf(whole(p.id), data)?.stuck),
    ) ?? []
  const provider = all.find((p) => p.id === whose)
  const login = useCallback(() => connected("chatgpt"), [connected])
  const ways = [
    ...all.map((p) => [p.id, providerName(p.id)] as const),
    ["compatible", m.compatible_new()] as const,
  ]
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
      <ToggleGroup
        aria-label={m.key_whose()}
        variant="outline"
        className="grid w-full grid-cols-3 gap-2.5 max-md:grid-cols-2"
        value={whose ? [whose] : []}
        onValueChange={([next]) => setWhose(next as string | undefined)}
      >
        {ways.map(([id, name]) => (
          <ToggleGroupItem
            key={id}
            value={id}
            className="h-13 min-w-0 justify-start gap-2.5 border-border px-3.5 text-left leading-tight font-normal whitespace-normal aria-pressed:border-foreground max-md:px-3 [&_svg]:size-5!"
          >
            {providerMarks[id]}
            {name}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>
      {whose === "chatgpt" && <ChatGPT connected={login} />}
      {provider && whose !== "chatgpt" && (
        <Key
          provider={provider}
          connected={() => connected(provider.id)}
          onKey={(key) => {
            const found = beginnings.find(([start]) => key.startsWith(start))
            if (found && all.some((p) => p.id === found[1])) setWhose(found[1])
          }}
        />
      )}
      {whose === "compatible" && (
        <>
          <p className="remark -mt-1 text-pretty text-muted-foreground">
            {m.first_compatible_text()}
          </p>
          <Compatible connected={named} />
        </>
      )}
    </div>
  )
}
