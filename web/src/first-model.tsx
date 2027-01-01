import { type ReactNode, useCallback, useEffect, useId, useRef, useState } from "react"

import { Head, Pick, Row } from "@/first-row"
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
  tryModel,
  useModels,
} from "@/lib/models"
import { ModelPicker, Offers, useNamed, Why } from "@/models"
import { m } from "@/paraglide/messages"
import { ChatGPT, Compatible, Key } from "@/providers"
import { Button } from "@/ui/button"
import { Field, FieldLabel } from "@/ui/field"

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

type Way = "login" | "key"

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
  const [way, setWay] = useState<Way>()
  const [other, setOther] = useState(false)
  const [naming, setNaming] = useState(false)
  const { allowed, ready } = own
  const byDefault = useByDefault()
  const wants = !!trouble || (!!wanted && !ready)
  const connected = modelProviders(data)
  const some = connected.length > 0

  useEffect(() => {
    if (wanted && !ready) box.current?.querySelector("button")?.focus()
  }, [wanted, ready])

  // The letter may fill the screen, and why it came back stands below it.
  const returned = !!trouble
  useEffect(() => {
    if (returned) box.current?.scrollIntoView({ block: "nearest" })
  }, [returned])

  // One is connected here to be used, whatever was used before.
  const chooses = useRef(choose)
  useEffect(() => {
    chooses.current = choose
  })
  const use = useCallback(
    (provider: string) => {
      setWay(undefined)
      setOther(false)
      const alone = (to: Target) => chooses.current(to)
      // Should it not answer now, the picker still shows what is used.
      chooseFirst(provider, allowed ? alone : chooseChat).catch(() => {})
    },
    [allowed],
  )
  const useLogin = useCallback(() => use("chatgpt"), [use])
  // Such a server suggests nothing, and may not even say what it has: the
  // model is for the user to name, in the field that is there from then on.
  const name = () => {
    setWay(undefined)
    setOther(false)
    setNaming(true)
  }
  useEffect(() => {
    if (naming && some) box.current?.querySelector("input")?.focus()
  }, [naming, some])

  const ways = [
    ...(connected.includes("chatgpt") ? [] : [["login", m.provider_chatgpt()] as const]),
    ["key", m.first_api()] as const,
  ]
  const pick = (
    <Pick
      label={m.key_whose()}
      value={way}
      of={ways}
      set={(next) => {
        setWay(next)
        setNaming(false)
      }}
    />
  )
  const label = (
    <span className="grid gap-0.5">
      {some ? (
        <label htmlFor={id} className={wants ? "text-waiting" : ""}>
          {m.models_model()}
        </label>
      ) : (
        <span className={wants ? "text-waiting" : ""}>{m.models_model()}</span>
      )}
      {wanted && !ready ? (
        <span className="remark text-waiting">{m.first_model_wanted()}</span>
      ) : (
        some &&
        !allowed &&
        !trouble && (
          <span className="remark text-done">
            {m.first_connected({ name: connected.map(providerName).join(m.list_separator()) })}
          </span>
        )
      )}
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
          more={{
            label: m.first_other_model(),
            open() {
              setOther(true)
              if (ways.length === 1) setWay("key")
            },
          }}
          label={label}
        >
          {children}
        </ModelPicker>
      ) : (
        <Head label={label}>{data && pick}</Head>
      )}
      <Offers />
      {some && other && (
        <Head label={m.first_other_model()}>
          <span className="flex flex-wrap items-center gap-2">
            {ways.length > 1 && pick}
            <Button
              variant="ghost"
              className="max-md:h-11"
              onClick={() => {
                setOther(false)
                setWay(undefined)
              }}
            >
              {m.provider_not_now()}
            </Button>
          </span>
        </Head>
      )}
      {way === "login" && <ChatGPT connected={useLogin} />}
      {way === "key" && <ByKey connected={use} named={name} />}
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

function ByKey({
  connected,
  named,
}: {
  connected(provider: string): void
  /** One that is compatible is connected, under a name of its own. */
  named(): void
}) {
  const { data } = useModels()
  const [whose, setWhose] = useState("anthropic")
  const all =
    data?.providers.filter((p) => p.id !== "chatgpt" && !p.compatible && !p.onlySpeaks) ?? []
  const provider = all.find((p) => p.id === whose)
  return (
    <div className="grid gap-4">
      <Field>
        <FieldLabel>{m.key_whose()}</FieldLabel>
        <Pick
          label={m.key_whose()}
          value={whose}
          of={[
            ...all.map((p) => [p.id, providerName(p.id)] as const),
            ["other", m.first_other()] as const,
          ]}
          // Pressing the chosen one again would leave none.
          set={(next) => next && setWhose(next)}
        />
      </Field>
      {provider ? (
        <Key
          provider={provider}
          connected={() => connected(whose)}
          onKey={(key) => {
            const found = beginnings.find(([start]) => key.startsWith(start))
            if (found) setWhose(found[1])
          }}
        />
      ) : (
        <>
          <p className="remark -mt-1 text-pretty text-muted-foreground">{m.first_other_note()}</p>
          <Compatible connected={named} />
        </>
      )}
    </div>
  )
}
