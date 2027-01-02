import { Code, ConnectError } from "@connectrpc/connect"
import { Light } from "@letterati/react"
import { createFileRoute, Link, Navigate, redirect, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft } from "lucide-react"
import { type RefObject, useId, useRef, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { Choice } from "@/choice"
import { useCodingOpening } from "@/coding-opening"
import { Composer } from "@/composer"
import { isHere, useAgents } from "@/lib/agents"
import { choices, vendors } from "@/lib/coding"
import { compactCommand } from "@/lib/compact-command"
import type { Kept } from "@/lib/files"
import { touch } from "@/lib/look"
import type { Person } from "@/lib/mention"
import { api, known } from "@/lib/rooms"
import { useSpaces } from "@/lib/spaces"
import { isGone, zone } from "@/lib/talk"
import { clear } from "@/lib/uploads"
import { uuid } from "@/lib/uuid"
import { setChosen, setWords, useChosen, useWords } from "@/lib/words"
import { m } from "@/paraglide/messages"
import { buttonVariants } from "@/ui/button"

const draft = "rooms/new"

/** Where a coding agent is to work, and which if that is known, when one comes to open a
 * room beside others there. */
interface Beginning {
  space?: string
  directory?: string
  coding?: string
}
const named = (value: unknown) => (typeof value === "string" && value ? value : undefined)

export const Route = createFileRoute("/rooms/new")({
  component: New,
  validateSearch: ({ space, directory, coding }: Record<string, unknown>): Beginning => ({
    space: named(space),
    directory: named(directory),
    coding: named(coding),
  }),
  // Chosen once, as if by hand. What one chooses instead stays when the page is loaded
  // again.
  beforeLoad({ search: { space, directory, coding } }) {
    if (!space || !directory) return
    choices.change((now) => ({
      ...now,
      spaceId: space,
      directories: { ...now.directories, [space]: directory },
    }))
    if (coding && vendors[coding]) setChosen(draft, [coding])
    // oxlint-disable-next-line typescript/only-throw-error -- the router's way
    throw redirect({ to: "/rooms/new", search: {}, replace: true })
  },
})

function New() {
  const agents = useAgents()
  const { data, isPending } = useSpaces()
  // Nothing is to move under the finger once the page is there.
  if (!agents || isPending) return null
  const awake = agents.filter(isHere)
  // A coding agent works on a machine, and needs nothing else.
  const machines = !!data?.spaces.length
  if (!machines && awake.length === 0) return <Navigate to="/" replace />
  return <Opening agents={awake} programs={machines ? Object.values(vendors) : []} />
}

/** Opens a room with an agent. */
async function talk(agent: string, id: string, text: string, files: Kept[]) {
  try {
    const fileIds = files.map((f) => f.id)
    await known(id, () => api.open({ id, agentIds: [agent], text, fileIds, timeZone: zone }))
    return { opened: true }
  } catch (error) {
    if (isGone(error)) return { opened: false, failed: m.files_gone() }
    const long = ConnectError.from(error).code === Code.InvalidArgument
    return { opened: false, failed: long ? m.chat_too_long() : m.models_failed() }
  }
}

/** A room is opened as a letter is begun: with the one it is for, and the first
 * words. The light goes round whoever is chosen and runs down to the box; until
 * then there is none. There is only one, so that it is plain who hears those
 * words: others are invited in the room. */
function Opening({ agents, programs }: { agents: Agent[]; programs: Person[] }) {
  const navigate = useNavigate()
  const words = useRef<HTMLDivElement>(null)
  const box = useRef<HTMLDivElement>(null)
  const field = useRef<HTMLTextAreaElement>(null)
  const only = useId()
  const [portraits] = useState(() => new Map<string, RefObject<HTMLSpanElement | null>>())
  const text = useWords(draft)
  const chosen = useChosen(draft)
  const kept = useWords(`${draft}/id`)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  /** Whether it was sent to nobody. */
  const [missed, setMissed] = useState(false)
  const [touched, setTouched] = useState(false)
  const all: Person[] = [...agents, ...programs]
  const one =
    // This browser may have kept several, from when a room could be opened so.
    chosen.map((id) => all.find((p) => p.id === id)).find(Boolean) ??
    // Where there is no choice nobody has to make one, but can still let go.
    (all.length === 1 && !touched ? all[0] : undefined)
  const coding = useCodingOpening(
    programs.find((p) => p.id === one?.id)?.id,
    () => setFailed(undefined),
    undefined,
    field,
  )
  const from = one ? portrait(one.id) : []

  // The light keeps the folds of a name while it goes out.
  const [last, setLast] = useState(one)
  if (one && one.id !== last?.id) setLast(one)

  function portrait(id: string) {
    const found = portraits.get(id) ?? { current: null }
    portraits.set(id, found)
    return found
  }

  function choose(id: string, pointed: boolean) {
    setFailed(undefined)
    setMissed(false)
    setTouched(true)
    setChosen(draft, id === one?.id ? [] : [id])
    // Whoever chooses with the keyboard may want to choose another.
    if (pointed && !touch) field.current?.focus({ preventScroll: true })
  }

  async function begin(said: string, files: Kept[]) {
    if (busy) return
    if (!one) return setMissed(true)
    if (coding && compactCommand(said)) return setFailed(m.compact_new_room({ name: one.name }))
    setBusy(true)
    setFailed(undefined)
    // Should only the core's answer be lost, the next try is for the same room.
    const id = kept || uuid()
    setWords(`${draft}/id`, id)
    const first = said.trim()
    const { opened, failed: why } = await (coding
      ? coding.open(id, first, files)
      : talk(one.id, id, first, files))
    setBusy(false)
    if (!opened) return setFailed(why)
    for (const key of [draft, `${draft}/to`, `${draft}/id`]) setWords(key, "")
    clear(draft)
    await navigate({ to: "/rooms/$roomId", params: { roomId: id }, replace: true })
  }

  const rows = [
    { label: m.room_choose(), people: agents },
    { label: m.coding_which(), people: programs },
  ].filter((row) => row.people.length > 0)
  return (
    <div className="flex h-full min-w-0">
      <div className="h-full min-w-0 flex-1 overflow-y-auto">
        <div className="relative isolate min-h-full">
          <div className="pointer-events-none absolute inset-x-0 top-0 -z-10 h-dvh">
            <Light
              source={from}
              hue={one?.hue}
              clear={words}
              into={box}
              name={last?.name}
              stir={text}
            />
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
              rows.length > 1 ? "pt-[18vh] max-md:pt-[10vh]" : "pt-[24vh] max-md:pt-[14vh]",
            )}
          >
            <p id={only} className="sr-only">
              {m.room_choose_only_one()}
            </p>
            {rows.map(({ label, people }) => (
              <Choice
                key={label}
                label={label}
                people={people}
                about={only}
                chosen={one?.id}
                portrait={portrait}
                choose={choose}
              />
            ))}
            <div ref={words} className="mt-3.5 mb-6.5 max-w-150 text-center">
              <h1 className="heading-2 text-balance break-keep wrap-anywhere">
                {one?.name ?? m.room_choose()}
              </h1>
              {/* It keeps its place while there is nothing to say. */}
              <output
                className={cn(
                  "ui block min-h-lh wrap-anywhere",
                  missed ? "text-stuck" : "text-muted-foreground",
                )}
              >
                {missed
                  ? m.room_choose_first()
                  : coding
                    ? coding.where
                    : one && m.room_choose_one()}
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
                near={one && !coding ? [one.id] : []}
                tall
                name={one?.name ?? m.room_choose_nobody()}
                hue={one?.hue}
                from={from}
                fieldRef={field}
                placeholder={
                  one
                    ? (coding ? m.coding_first : m.room_first_one)({ name: one.name })
                    : m.room_first()
                }
                tools={coding?.tools}
                send={(said, _, files) => void begin(said, files)}
              />
            </div>
          </div>
        </div>
      </div>
      {coding?.beside}
    </div>
  )
}
