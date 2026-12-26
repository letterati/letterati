import { useCallback, useEffect, useId, useRef, useState } from "react"
import { KeyRound } from "lucide-react"

import type { Draft } from "@/lib/draft"
import {
  chooseChat,
  chooseFirst,
  firstOf,
  listOf,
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
import { FieldLabel } from "@/ui/field"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

interface OwnModel {
  /** Whether the agent may have a model of its own; what is chosen is everyone's
   * otherwise. */
  allowed: boolean
  model?: Draft["model"]
  /** There is a model to wake the agent with. */
  ready: boolean
}

/** The model a letter goes with, as far as it still can: its provider may be
 * gone since it was chosen. */
export function useOwnModel(chosen: Draft["model"], allowed: boolean): OwnModel {
  const { data } = useModels()
  const there = data?.providers.some((p) => p.connected && p.id === chosen?.provider)
  const model = allowed && there ? chosen : undefined
  return { allowed, model, ready: !!model || !!firstOf(data) }
}

/** The model, under the first letter. It is worded as plainly as the settings
 * are: a formality, not part of the letter. It may be seen to before the
 * letter, after it, or when the letter is sent. */
export function FirstModel({
  own,
  choose,
  held,
  trouble,
  again,
  busy,
}: {
  own: OwnModel
  /** Chooses one for this letter; the default without any. */
  choose(model: Draft["model"]): void
  /** The letter waits for a model. */
  held: boolean
  /** Why the letter came back. */
  trouble?: Reason
  again(): void
  busy: boolean
}) {
  const id = useId()
  const box = useRef<HTMLDivElement>(null)
  const { data, error } = useModels()
  const [way, setWay] = useState<"login" | "key" | "compatible">()
  const [other, setOther] = useState(false)
  const [naming, setNaming] = useState(false)
  const { allowed, ready } = own
  const named = useNamed()
  const byDefault = firstOf(data)
  const wants = !!trouble || (held && !ready)
  const connected = data?.providers.filter((p) => p.connected).map((p) => p.id) ?? []
  const offering = !!data && (connected.length === 0 || other)

  useEffect(() => {
    if (held && !ready) box.current?.querySelector("button")?.focus()
  }, [held, ready])

  // The letter may fill the screen, and why it came back stands below it.
  const returned = !!trouble
  useEffect(() => {
    if (returned) box.current?.scrollIntoView({ block: "nearest" })
  }, [returned])

  const close = useCallback(() => setWay(undefined), [])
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
    if (naming) box.current?.querySelector("input")?.focus()
  }, [naming])

  return (
    <section
      ref={box}
      aria-label={m.models_model()}
      className={`mt-7 grid grid-cols-[minmax(0,1fr)] gap-3 border-t pt-4 ${wants ? "border-waiting" : ""}`}
    >
      {trouble && <Why reason={trouble} />}
      {error && !data && <p className="ui text-stuck">{m.models_failed()}</p>}
      <ModelPicker
        id={id}
        chosen={allowed ? own.model : byDefault}
        unset={
          allowed
            ? byDefault
              ? m.models_default_is({ model: named(byDefault).label })
              : listOf(data, "chat").length > 0
                ? m.models_default_is({ model: m.why_not_connected() })
                : m.models_default_none()
            : undefined
        }
        choose={async (to) => {
          if (!allowed) return to && chooseChat(to)
          if (to) await tryModel(to)
          choose(to)
        }}
        label={
          connected.length > 0 ? (
            <label htmlFor={id} className={wants ? "text-waiting" : "text-muted-foreground"}>
              {m.models_model()}
            </label>
          ) : (
            <span className={wants ? "text-waiting" : "text-muted-foreground"}>
              {held ? m.first_held() : m.models_model()}
            </span>
          )
        }
      >
        {trouble && ready && (
          <Button variant="outline" className="max-md:h-11" disabled={busy} onClick={again}>
            {m.first_again()}
          </Button>
        )}
      </ModelPicker>
      <Offers />
      {connected.length > 0 && !other && (
        <Button
          variant="ghost"
          className="-ml-2.5 justify-self-start text-muted-foreground max-md:h-11"
          onClick={() => setOther(true)}
        >
          {m.first_other_model()}
        </Button>
      )}
      {offering && !way && (
        <div className="grid gap-2">
          <div className="flex flex-wrap gap-2">
            {!connected.includes("chatgpt") && (
              <Button variant="outline" className="max-md:h-11" onClick={() => setWay("login")}>
                {m.first_chatgpt()}
              </Button>
            )}
            <Button variant="outline" className="max-md:h-11" onClick={() => setWay("key")}>
              <KeyRound />
              {m.key_label()}
            </Button>
            <Button
              variant="outline"
              className="max-md:h-11"
              onClick={() => {
                setWay("compatible")
                setNaming(false)
              }}
            >
              {m.compatible_new()}
            </Button>
          </div>
          <p className="label text-pretty text-muted-foreground">{m.first_key_note()}</p>
        </div>
      )}
      {way === "login" && <ChatGPT close={close} connected={useLogin} />}
      {way === "key" && <AnyKey close={close} connected={use} />}
      {way === "compatible" && <Compatible close={close} connected={name} />}
    </section>
  )
}

/** The longer beginnings come first: OpenAI's is part of two others. */
const beginnings = [
  ["sk-ant-", "anthropic"],
  ["sk-or-", "openrouter"],
  ["AIza", "gemini"],
  ["sk-", "openai"],
] as const

function AnyKey({ close, connected }: { close(): void; connected(provider: string): void }) {
  const id = useId()
  const { data } = useModels()
  const [whose, setWhose] = useState("anthropic")
  const all = data?.providers.filter((p) => p.id !== "chatgpt" && !p.compatible) ?? []
  const provider = all.find((p) => p.id === whose)
  if (!provider) return null
  return (
    <div className="grid gap-3">
      <div className="grid gap-2">
        <FieldLabel id={id}>{m.key_whose()}</FieldLabel>
        <ToggleGroup
          aria-labelledby={id}
          variant="outline"
          className="flex-wrap"
          value={[whose]}
          // Pressing the chosen one again would leave none.
          onValueChange={([next]) => next && setWhose(next)}
        >
          {all.map((p) => (
            <ToggleGroupItem key={p.id} value={p.id} className="max-md:h-11">
              {providerName(p.id)}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      </div>
      <Key
        brief
        provider={provider}
        close={close}
        connected={() => connected(whose)}
        onKey={(key) => {
          const found = beginnings.find(([start]) => key.startsWith(start))
          if (found) setWhose(found[1])
        }}
      />
    </div>
  )
}
