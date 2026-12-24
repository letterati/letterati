import { Code, ConnectError } from "@connectrpc/connect"
import { Light } from "@letterati/react"
import { createFileRoute, Link, Navigate, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft } from "lucide-react"
import { type RefObject, useRef, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { Choice } from "@/choice"
import { type CodingOpening, useCodingOpening } from "@/coding-opening"
import { Composer } from "@/composer"
import { useAgents } from "@/lib/agents"
import { choose as chose } from "@/lib/choosing"
import { vendors } from "@/lib/coding"
import type { Kept } from "@/lib/files"
import { locale, touch } from "@/lib/look"
import type { Person } from "@/lib/mention"
import { joined } from "@/lib/names"
import { api, known } from "@/lib/rooms"
import { useSpaces } from "@/lib/spaces"
import { isGone, zone } from "@/lib/talk"
import { clear } from "@/lib/uploads"
import { uuid } from "@/lib/uuid"
import { setChosen, setWords, useChosen, useWords } from "@/lib/words"
import { m } from "@/paraglide/messages"
import { buttonVariants } from "@/ui/button"

export const Route = createFileRoute("/rooms/new")({ component: New })

function New() {
  const agents = useAgents()
  const { data, isPending } = useSpaces()
  // Nothing is to move under the finger once the page is there.
  if (!agents || isPending) return null
  const awake = agents.filter((a) => a.awake && !a.dormantSince)
  // A coding agent works on a machine, and needs nothing else.
  const machines = !!data?.spaces.length
  if (!machines && awake.length === 0) return <Navigate to="/" replace />
  return <Opening agents={awake} programs={machines ? Object.values(vendors) : []} />
}

const draft = "rooms/new"

/** A room is opened as a letter is begun: with those it is for, and the first
 * words. One light goes round all who are chosen and runs down to the box;
 * until somebody is chosen there is none. A room has some agents, or a coding
 * agent and one agent at most; whoever cannot come says why, and nobody who
 * was chosen is taken away for it. */
function Opening({ agents, programs }: { agents: Agent[]; programs: Person[] }) {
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
  const program = programs.find((p) => chosen.includes(p.id))
  const invited = agents.filter((a) => chosen.includes(a.id))
  const there: Person[] = program ? [...invited, program] : invited
  const coding = useCodingOpening(program?.id, invited[0], () => setFailed(undefined))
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

  const pressed = (id: string) =>
    chose(
      id,
      there.map((a) => a.id),
      programs.map((p) => p.id),
    )

  function choose(id: string, pointed: boolean) {
    setFailed(undefined)
    const next = pressed(id)
    // It is always a coding agent that has room for one only.
    const { name } = program ?? programs.find((p) => p.id === id) ?? {}
    setRefused(!next && name ? m.coding_one_agent({ name }) : undefined)
    if (!next) return
    setChosen(draft, next)
    // Whoever chooses with the keyboard may want to choose another.
    if (pointed && !touch) field.current?.focus({ preventScroll: true })
  }

  const talk: CodingOpening["open"] = async (id, said, files) => {
    try {
      const agentIds = there.map((a) => a.id)
      const fileIds = files.map((f) => f.id)
      await known(id, () => api.open({ id, agentIds, text: said, fileIds, timeZone: zone }))
      return { opened: true }
    } catch (error) {
      if (isGone(error)) return { opened: false, failed: m.files_gone() }
      const long = ConnectError.from(error).code === Code.InvalidArgument
      return { opened: false, failed: long ? m.chat_too_long() : m.models_failed() }
    }
  }

  async function begin(said: string, files: Kept[]) {
    if (busy) return
    if (!first) return setRefused(m.room_choose_first())
    setBusy(true)
    setFailed(undefined)
    // Should only the core's answer be lost, the next try is for the same room.
    const id = kept || uuid()
    setWords(`${draft}/id`, id)
    const { opened, failed: why } = await (coding ?? { open: talk }).open(id, said.trim(), files)
    setBusy(false)
    if (!opened) return setFailed(why)
    for (const key of [draft, `${draft}/to`, `${draft}/id`]) setWords(key, "")
    clear(draft)
    await navigate({ to: "/rooms/$roomId", params: { roomId: id }, replace: true })
  }

  const names = joined(
    there.map((a) => a.name),
    locale.get(),
  )
  const rows = [
    { label: m.room_choose(), people: agents },
    { label: m.coding_which(), people: programs },
  ].filter((row) => row.people.length > 0)
  /** What will happen once the words are sent. */
  const then = coding
    ? coding.where
    : one
      ? m.room_choose_one()
      : first
        ? m.room_choose_several()
        : agents.length > 0
          ? m.room_choose_none()
          : m.coding_choose_none()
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
        <div
          className={cn(
            "grid grid-cols-[minmax(0,1fr)] justify-items-center px-6 pb-14 max-md:px-3.5",
            rows.length > 1 ? "pt-[14vh] max-md:pt-[7vh]" : "pt-[24vh] max-md:pt-[14vh]",
          )}
        >
          {rows.map(({ label, people }) => (
            <Choice
              key={label}
              label={label}
              people={people}
              chosen={there.map((a) => a.id)}
              barred={(id) => !pressed(id)}
              portrait={portrait}
              choose={choose}
            />
          ))}
          <div ref={words} className="mt-3.5 mb-6.5 max-w-150 text-center">
            <h1 className="heading-2 text-balance break-keep wrap-anywhere">
              {names || m.room_choose()}
            </h1>
            <output
              className={cn(
                "ui block wrap-anywhere",
                refused ? "text-stuck" : "text-muted-foreground",
              )}
            >
              {refused ?? then}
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
              // With a coding agent there, the agent has the first word.
              name={(coding ? first?.name : names) || m.room_everyone()}
              hue={one?.hue}
              from={lights}
              fieldRef={field}
              placeholder={
                coding
                  ? m.coding_first()
                  : one
                    ? m.room_first_one({ name: one.name })
                    : first
                      ? m.room_first_several()
                      : m.room_first()
              }
              tools={coding?.tools}
              send={(said, _, files) => void begin(said, files)}
            />
          </div>
          {coding && <div className="mt-4 w-full max-w-165 border bg-card p-4">{coding.place}</div>}
        </div>
      </div>
    </div>
  )
}
