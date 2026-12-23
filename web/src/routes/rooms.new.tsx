import { Code, ConnectError } from "@connectrpc/connect"
import { Light, Seal } from "@letterati/react"
import { createFileRoute, Link, Navigate, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft } from "lucide-react"
import { useRef, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { Composer } from "@/composer"
import { useAgents } from "@/lib/agents"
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
 * words. The light is that of whoever was chosen first, and runs down to the
 * box; until somebody is chosen there is none. */
function Opening({ agents }: { agents: Agent[] }) {
  const navigate = useNavigate()
  const portrait = useRef<HTMLSpanElement>(null)
  const title = useRef<HTMLDivElement>(null)
  const name = useRef<HTMLSpanElement>(null)
  const box = useRef<HTMLDivElement>(null)
  const chosen = useChosen(draft)
  const kept = useWords(`${draft}/id`)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const there = chosen.flatMap((id) => agents.find((a) => a.id === id) ?? [])
  const [first] = there

  function toggle(id: string) {
    setFailed(undefined)
    setChosen(draft, chosen.includes(id) ? chosen.filter((c) => c !== id) : [...chosen, id])
  }

  async function begin(text: string) {
    if (busy) return
    if (!first) return setFailed(m.room_choose_first())
    setBusy(true)
    setFailed(undefined)
    // Should only the core's answer be lost, the next try is for the same room.
    const id = kept || uuid()
    setWords(`${draft}/id`, id)
    try {
      await open({ id, agentIds: there.map((a) => a.id), text: text.trim(), timeZone: zone })
    } catch (error) {
      const long = ConnectError.from(error).code === Code.InvalidArgument
      setFailed(long ? m.chat_too_long() : m.models_failed())
      setBusy(false)
      return
    }
    for (const key of [draft, `${draft}/to`, `${draft}/id`]) setWords(key, "")
    await navigate({ to: "/rooms/$roomId", params: { roomId: id }, replace: true })
  }

  return (
    <div className="h-full overflow-y-auto">
      <div className="relative isolate min-h-full">
        <div className="pointer-events-none absolute inset-x-0 top-0 -z-10 h-dvh">
          {first && (
            <Light
              source={portrait}
              clear={[title, name]}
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
            {agents.map(({ id, name: called, hue }) => {
              const on = chosen.includes(id)
              return (
                <button
                  key={id}
                  type="button"
                  aria-pressed={on}
                  onClick={() => toggle(id)}
                  className="grid w-24 justify-items-center gap-2 py-2 outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <Seal
                    name={called}
                    hue={hue}
                    size={56}
                    filled={on}
                    portraitRef={id === first?.id ? portrait : undefined}
                  />
                  <span
                    ref={id === first?.id ? name : undefined}
                    className={cn("label max-w-full truncate px-1", !on && "text-muted-foreground")}
                  >
                    {called}
                  </span>
                </button>
              )
            })}
          </fieldset>
          <div ref={box} className="mt-9 w-full max-w-165">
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
              placeholder={m.room_first()}
              send={(text) => void begin(text)}
            />
          </div>
        </div>
      </div>
    </div>
  )
}
