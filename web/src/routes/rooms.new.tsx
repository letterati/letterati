import { Code, ConnectError } from "@connectrpc/connect"
import { Light } from "@letterati/react"
import { createFileRoute, Link, Navigate, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft } from "lucide-react"
import { type RefObject, useRef, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { Choice } from "@/choice"
import { Composer } from "@/composer"
import { useAgents } from "@/lib/agents"
import { locale, touch } from "@/lib/look"
import { joined } from "@/lib/names"
import { open } from "@/lib/rooms"
import { zone } from "@/lib/talk"
import { uuid } from "@/lib/uuid"
import { setChosen, setWords, useChosen, useWords } from "@/lib/words"
import { m } from "@/paraglide/messages"
import { buttonVariants } from "@/ui/button"

export const Route = createFileRoute("/rooms/new")({ component: New })

function New() {
  const agents = useAgents()
  if (!agents) return null
  const awake = agents.filter((a) => a.awake)
  return awake.length > 0 ? <Opening agents={awake} /> : <Navigate to="/" replace />
}

const draft = "rooms/new"

/** A room is opened as a letter is begun: with those it is for, and the first
 * words. One light goes round all who are chosen and runs down to the box;
 * until somebody is chosen there is none. */
function Opening({ agents }: { agents: Agent[] }) {
  const navigate = useNavigate()
  const words = useRef<HTMLDivElement>(null)
  const box = useRef<HTMLDivElement>(null)
  const field = useRef<HTMLTextAreaElement>(null)
  const [portraits] = useState(() => new Map<string, RefObject<HTMLSpanElement | null>>())
  const text = useWords(draft)
  const chosen = useChosen(draft)
  const kept = useWords(`${draft}/id`)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  /** Why what was just tried cannot be. */
  const [refused, setRefused] = useState<string>()
  // As they stand on the page, not as they were chosen: nobody leads.
  const there = agents.filter((a) => chosen.includes(a.id))
  const [first] = there
  const one = there.length === 1 ? first : undefined
  const lights = there.map(({ id, hue }) => ({ source: portrait(id), hue }))

  // The light has the folds of one name. They stay while that one is chosen,
  // so that they do not leap with everybody who joins, and while it goes out.
  const [folds, setFolds] = useState(first)
  if (first && !there.some((a) => a.id === folds?.id)) setFolds(first)

  function portrait(id: string) {
    const found = portraits.get(id) ?? { current: null }
    portraits.set(id, found)
    return found
  }

  function choose(id: string, pointed: boolean) {
    setFailed(undefined)
    setRefused(undefined)
    const now = there.map((a) => a.id)
    setChosen(draft, now.includes(id) ? now.filter((c) => c !== id) : [...now, id])
    // Whoever chooses with the keyboard may want to choose another.
    if (pointed && !touch) field.current?.focus({ preventScroll: true })
  }

  async function begin(said: string) {
    if (busy) return
    if (!first) return setRefused(m.room_choose_first())
    setBusy(true)
    setFailed(undefined)
    // Should only the core's answer be lost, the next try is for the same room.
    const id = kept || uuid()
    setWords(`${draft}/id`, id)
    try {
      await open({ id, agentIds: there.map((a) => a.id), text: said.trim(), timeZone: zone })
    } catch (error) {
      const long = ConnectError.from(error).code === Code.InvalidArgument
      setFailed(long ? m.chat_too_long() : m.models_failed())
      setBusy(false)
      return
    }
    for (const key of [draft, `${draft}/to`, `${draft}/id`]) setWords(key, "")
    await navigate({ to: "/rooms/$roomId", params: { roomId: id }, replace: true })
  }

  const names = joined(
    there.map((a) => a.name),
    locale.get(),
  )
  return (
    <div className="h-full overflow-y-auto">
      <div className="relative isolate min-h-full">
        <div className="pointer-events-none absolute inset-x-0 top-0 -z-10 h-dvh">
          <Light source={lights} clear={words} into={box} name={folds?.name} stir={text} />
        </div>
        <Link
          to="/"
          aria-label={m.nav_back()}
          className={cn(
            buttonVariants({ variant: "ghost", size: "icon" }),
            "absolute top-1.5 left-1.5 z-10 size-11 md:hidden",
          )}
        >
          <ArrowLeft />
        </Link>
        <div className="grid grid-cols-[minmax(0,1fr)] justify-items-center px-6 pt-[24vh] pb-14 max-md:px-3.5 max-md:pt-[14vh]">
          <Choice
            label={m.room_choose()}
            people={agents}
            chosen={there.map((a) => a.id)}
            portrait={portrait}
            choose={choose}
          />
          <div ref={words} className="mt-3.5 mb-6.5 max-w-150 text-center">
            <h1 className="heading-2 text-balance break-keep wrap-anywhere">
              {names || m.room_choose()}
            </h1>
            <output className={cn("ui block", refused ? "text-stuck" : "text-muted-foreground")}>
              {refused ??
                (one
                  ? m.room_choose_one()
                  : first
                    ? m.room_choose_several()
                    : m.room_choose_none())}
            </output>
          </div>
          {failed && (
            <p role="alert" className="ui w-full max-w-165 pb-3 text-stuck">
              {failed}
            </p>
          )}
          <div ref={box} className="w-full max-w-165">
            <Composer
              draft={draft}
              name={names || m.room_everyone()}
              hue={one?.hue}
              from={lights}
              fieldRef={field}
              placeholder={
                one
                  ? m.room_first_one({ name: one.name })
                  : first
                    ? m.room_first_several()
                    : m.room_first()
              }
              send={(said) => void begin(said)}
            />
          </div>
        </div>
      </div>
    </div>
  )
}
