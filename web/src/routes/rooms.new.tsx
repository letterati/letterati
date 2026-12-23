import { Code, ConnectError } from "@connectrpc/connect"
import { Light, Seal } from "@letterati/react"
import { createFileRoute, Link, Navigate, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft } from "lucide-react"
import { type RefObject, useRef, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { Place, usePlace } from "@/coding-place"
import { SettingsLine } from "@/coding-settings"
import { Composer } from "@/composer"
import { useAgents } from "@/lib/agents"
import { asConfigured, choices, isMissing, openCoding, type Settings, vendors } from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { whole } from "@/lib/path"
import { api, known } from "@/lib/rooms"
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
 * words. The light is that of whoever was chosen first, and runs down to the
 * box; until somebody is chosen there is none. A room has some agents or one
 * coding agent, so to choose one of these takes back the others. */
function Opening({ agents }: { agents: Agent[] }) {
  const navigate = useNavigate()
  const portrait = useRef<HTMLSpanElement>(null)
  const title = useRef<HTMLDivElement>(null)
  const name = useRef<HTMLSpanElement>(null)
  const or = useRef<HTMLParagraphElement>(null)
  const box = useRef<HTMLDivElement>(null)
  const chosen = useChosen(draft)
  const kept = useWords(`${draft}/id`)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [wrong, setWrong] = useState<string>()
  const vendor = chosen.find((id) => id in vendors)
  const place = usePlace(vendor)
  const settings = place.settings ?? asConfigured
  const there: Person[] = vendor
    ? [vendors[vendor]!]
    : chosen.flatMap((id) => agents.find((a) => a.id === id) ?? [])
  const [first] = there

  function clear() {
    setFailed(undefined)
    setWrong(undefined)
  }
  function toggle(id: string) {
    clear()
    if (chosen.includes(id))
      return setChosen(
        draft,
        chosen.filter((c) => c !== id),
      )
    setChosen(draft, id in vendors ? [id] : [...chosen.filter((c) => !(c in vendors)), id])
  }

  /** Opens it, or says what is missing for that. */
  async function work(who: Person, id: string, text: string) {
    const { space, ready, standing, directory } = place
    const path = directory.trim()
    if (!space) return setFailed(m.coding_choose_space())
    if (!ready) return setFailed(m.coding_not_ready({ name: who.name }))
    if (!path) return setWrong(m.coding_directory_none())
    if (!whole(path)) return setWrong(m.coding_directory_whole())
    try {
      await openCoding({
        id,
        spaceId: space.id,
        directory: path,
        vendor: vendors[who.id]!.vendor,
        // What was chosen for another machine may not be possible on this one.
        settings: { ...settings, free: settings.free && !standing?.notFree },
        text,
      })
      return true
    } catch (error) {
      const { code } = ConnectError.from(error)
      if (isMissing(error)) setWrong(m.coding_directory_missing())
      else if (code === Code.FailedPrecondition) setFailed(m.coding_not_opened())
      else setFailed(code === Code.InvalidArgument ? m.chat_too_long() : m.models_failed())
    }
  }

  async function talk(id: string, text: string) {
    try {
      const agentIds = there.map((a) => a.id)
      await known(id, () => api.open({ id, agentIds, text, timeZone: zone }))
      return true
    } catch (error) {
      const long = ConnectError.from(error).code === Code.InvalidArgument
      setFailed(long ? m.chat_too_long() : m.models_failed())
    }
  }

  async function begin(text: string) {
    if (busy) return
    if (!first) return setFailed(m.room_choose_first())
    setBusy(true)
    clear()
    // Should only the core's answer be lost, the next try is for the same room.
    const id = kept || uuid()
    setWords(`${draft}/id`, id)
    const opened = await (vendor ? work(first, id, text.trim()) : talk(id, text.trim()))
    setBusy(false)
    if (!opened) return
    for (const key of [draft, `${draft}/to`, `${draft}/id`]) setWords(key, "")
    await navigate({ to: "/rooms/$roomId", params: { roomId: id }, replace: true })
  }

  const someone = (person: Person) => ({
    person,
    on: chosen.includes(person.id),
    toggle: () => toggle(person.id),
    ...(person.id === first?.id && { portrait, label: name }),
  })

  return (
    <div className="h-full overflow-y-auto">
      <div className="relative isolate min-h-full">
        <div className="pointer-events-none absolute inset-x-0 top-0 -z-10 h-dvh">
          {first && (
            <Light
              source={portrait}
              clear={vendor ? [or, name] : [title, name]}
              into={box}
              name={first.name}
              hue={first.hue}
            />
          )}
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
        <div className="grid grid-cols-[minmax(0,1fr)] justify-items-center px-6 pt-[20vh] pb-14 max-md:px-3.5 max-md:pt-[14vh]">
          <div ref={title} className="grid justify-items-center gap-1 text-center">
            <h1 className="heading-2">{m.room_new()}</h1>
            <p id="whom" className="ui text-muted-foreground">
              {m.room_choose()}
            </p>
          </div>
          <fieldset
            aria-labelledby="whom"
            className="mt-7 flex max-w-165 flex-wrap justify-center gap-x-2 gap-y-3"
          >
            {agents.map((agent) => (
              <Someone key={agent.id} {...someone(agent)} />
            ))}
          </fieldset>
          <p
            ref={or}
            id="or"
            className="ui mt-6 px-2 text-center text-balance text-muted-foreground"
          >
            {m.coding_or()}
          </p>
          <fieldset
            aria-labelledby="or"
            className="mt-3 flex max-w-165 flex-wrap justify-center gap-x-2 gap-y-3"
          >
            {Object.values(vendors).map((one) => (
              <Someone key={one.id} {...someone(one)} />
            ))}
          </fieldset>
          {vendor && (
            <div className="mt-7 w-full max-w-165 border bg-card p-4">
              <Place who={vendors[vendor]!} place={place} wrong={wrong} changed={clear} />
            </div>
          )}
          <div ref={box} className={cn("w-full max-w-165", vendor ? "mt-6" : "mt-9")}>
            {failed && (
              <p role="alert" className="ui pb-2 text-stuck">
                {failed}
              </p>
            )}
            <Composer
              draft={draft}
              name={there.map((a) => a.name).join(m.list_separator()) || m.room_everyone()}
              hue={first?.hue}
              from={portrait}
              placeholder={vendor ? m.coding_first() : m.room_first()}
              tools={
                vendor && (
                  <SettingsLine
                    settings={settings}
                    choose={(to: Settings) =>
                      choices.change((now) => ({
                        ...now,
                        settings: { ...now.settings, [vendor]: to },
                      }))
                    }
                    standing={place.standing}
                    user={place.space?.place?.user}
                  />
                )
              }
              send={(text) => void begin(text)}
            />
          </div>
        </div>
      </div>
    </div>
  )
}

function Someone({
  person,
  on,
  toggle,
  portrait,
  label,
}: {
  person: Person
  on: boolean
  toggle(): void
  portrait?: RefObject<HTMLSpanElement | null>
  label?: RefObject<HTMLSpanElement | null>
}) {
  return (
    <button
      type="button"
      aria-pressed={on}
      onClick={toggle}
      className="grid w-24 justify-items-center gap-2 py-2 outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      <Seal {...person} size={56} filled={on} portraitRef={portrait} />
      <span
        ref={label}
        className={cn("label max-w-full truncate px-1", !on && "text-muted-foreground")}
      >
        {person.name}
      </span>
    </button>
  )
}
