import { type SubmitEvent, useEffect, useRef, useState } from "react"
import { ChevronDown } from "lucide-react"

import { NewMachine } from "@rpc/letterati/v1/agents_pb"
import { type Space, SpaceError_Kind as Refusal, SpaceState } from "@rpc/letterati/v1/spaces_pb"

import { Head, Pick, Row } from "@/first-row"
import { Key } from "@/kibotos"
import type { Draft, Source } from "@/lib/draft"
import { address } from "@/lib/place"
import {
  api,
  isMade,
  isNew,
  refusal,
  standing,
  useAccount,
  useAct,
  useSpaces,
  useSteady,
} from "@/lib/spaces"
import { Why } from "@/models"
import { Card } from "@/page"
import { m } from "@/paraglide/messages"
import { longestName, type Place, Text } from "@/space-place"
import { State, Word } from "@/space-state"
import { Button } from "@/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"

export interface OwnMachine {
  from: Source | "none"
  /** The machine over SSH, once there is one. */
  space?: Space
  /** What to ask the core for; nothing where there is to be none, or nobody can tell yet. */
  own?: { case: "newMachine"; value: NewMachine } | { case: "spaceId"; value: string }
  /** Nothing is left to do before the letter. */
  ready: boolean
  /** The core has said what there is. */
  known: boolean
}

/** The machines over SSH that an agent can have to itself. */
const free = (spaces?: Space[]) => spaces?.filter((s) => !isMade(s) && s.grants.length === 0) ?? []

/** The machine an agent gets with its letter, as far as it still can. */
export function useOwnMachine({ machine, space: chosen }: Partial<Draft>): OwnMachine {
  const { data } = useSpaces()
  const account = useAccount().data
  const known = !!data && !!account
  const from = machine === "container" && data && !data.containers ? "none" : (machine ?? "none")
  switch (from) {
    case "container":
      return {
        from,
        own: { case: "newMachine", value: NewMachine.CONTAINER },
        ready: known,
        known,
      }
    case "kibotos":
      return {
        from,
        own: { case: "newMachine", value: NewMachine.KIBOTOS },
        ready: !!account?.connectedAt,
        known,
      }
    case "ssh": {
      const space = free(data?.spaces).find((s) => s.id === chosen)
      return {
        from,
        space,
        own: space && { case: "spaceId", value: space.id },
        ready: space?.state === SpaceState.CONNECTED,
        known,
      }
    }
    default:
      return { from, ready: known, known }
  }
}

/** What the machine is called where there is a word for it at most. */
export const machineName = ({ from, space }: OwnMachine) =>
  ({
    none: m.first_no_machine,
    kibotos: m.kibotos,
    ssh: () => space?.place?.name ?? m.first_ssh(),
    container: m.space_container,
  })[from]()

/** Where an agent runs programs. It can do without, so that comes first. */
export function MachineRow({
  machine,
  choose,
  wanted,
}: {
  machine: OwnMachine
  choose(draft: Pick<Draft, "machine" | "space">): void
  /** The letter cannot go before this one is connected. */
  wanted?: boolean
}) {
  const { data } = useSpaces()
  const { from, space, ready, known } = machine
  const wants = wanted && !ready
  const box = useRef<HTMLElement>(null)
  const there = free(data?.spaces)
  const inCloud = from === "kibotos" && ready

  useEffect(() => {
    if (wants) box.current?.scrollIntoView({ block: "nearest" })
  }, [wants])

  return (
    <Row label={m.first_machine()} ref={box}>
      <Head
        label={
          <span className="grid gap-0.5">
            <span className={wants ? "text-waiting" : ""}>{m.first_machine()}</span>
            {wants ? (
              <span className="remark text-waiting">{m.first_machine_wanted()}</span>
            ) : (
              inCloud && (
                <span className="remark text-done">{m.first_connected({ name: m.kibotos() })}</span>
              )
            )}
          </span>
        }
      >
        {known && (
          <Pick
            label={m.first_machine()}
            className="justify-end max-md:justify-start"
            value={from}
            of={[
              ["none", m.first_no_machine()],
              ["kibotos", m.kibotos()],
              ["ssh", m.first_ssh()],
              ...(data?.containers ? [["container", m.space_container()] as const] : []),
            ]}
            // Pressing the chosen one again would leave none.
            set={(next) => {
              if (!next) return
              // What a container is made of takes minutes to come the first time.
              if (next === "container") void api.fetchImage({}).catch(() => {})
              choose({
                machine: next === "none" ? undefined : next,
                // With one that is there already, there is nothing to fill in.
                space: next === "ssh" && there.length === 1 ? there[0]!.id : undefined,
              })
            }}
          />
        )}
      </Head>
      {known && (
        <p className="remark text-pretty text-muted-foreground">
          {{
            none: m.first_no_machine_text,
            kibotos: m.first_kibotos_text,
            ssh: m.first_ssh_text,
            container: m.first_container_text,
          }[from]()}
        </p>
      )}
      {known && from === "kibotos" && !ready && <Key />}
      {known && from === "ssh" && (
        <OverSSH
          key={space?.id}
          spaces={data?.spaces ?? []}
          there={there}
          space={space}
          choose={(id) => choose({ machine: "ssh", space: id })}
        />
      )}
    </Row>
  )
}

/** A machine over SSH: where it is, and then what it takes to connect it. */
function OverSSH({
  spaces,
  there,
  space,
  choose,
}: {
  spaces: Space[]
  there: Space[]
  space?: Space
  choose(id?: string): void
}) {
  const [moving, setMoving] = useState(false)
  if (!space || moving)
    return (
      <>
        {!space && there.length > 0 && <Which there={there} choose={choose} />}
        <Where
          names={spaces.flatMap((s) => (s === space ? [] : [s.place!.name]))}
          place={space?.place}
          save={async (place) => {
            if (space) await api.updateSpace({ spaceId: space.id, place })
            else choose((await api.createSpace({ place })).spaceId)
            setMoving(false)
          }}
        />
      </>
    )
  return <Chosen there={there} space={space} choose={choose} move={() => setMoving(true)} />
}

function Chosen({
  there,
  space: now,
  choose,
  move,
}: {
  there: Space[]
  space: Space
  choose(id?: string): void
  move(): void
}) {
  const space = useSteady(now)
  return (
    <>
      <Head label={<Which there={there} space={space} choose={choose} />}>
        <span className="flex items-center gap-2">
          <Word of={standing(space)} />
          {/* One that has let Letterati in before may be at work for somebody. */}
          {isNew(space) && (
            <Button variant="ghost" className="max-md:h-11" onClick={move}>
              {m.compatible_change()}
            </Button>
          )}
        </span>
      </Head>
      {space.state !== SpaceState.CONNECTED && (
        <Card>
          <State space={space} connecting />
        </Card>
      )}
    </>
  )
}

/** Those that are connected already, and the way to another. */
function Which({
  there,
  space,
  choose,
}: {
  there: Space[]
  space?: Space
  choose(id?: string): void
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button variant="outline" className="max-w-full min-w-0 justify-self-start max-md:h-11" />
        }
      >
        <span className="truncate">{space ? space.place!.name : m.first_ssh_there()}</span>
        <ChevronDown className="text-muted-foreground" />
      </DropdownMenuTrigger>
      <DropdownMenuContent className="w-auto max-w-80 min-w-56">
        <DropdownMenuRadioGroup value={space?.id ?? ""} onValueChange={choose}>
          {there.map(({ id, place }) => (
            <DropdownMenuRadioItem key={id} value={id} closeOnClick className="max-md:min-h-11">
              <span className="grid min-w-0">
                <span className="truncate">{place!.name}</span>
                <span className="caption truncate text-muted-foreground">{address(place!)}</span>
              </span>
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        {space && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem className="max-md:min-h-11" onClick={() => choose(undefined)}>
              {m.first_ssh_other()}
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** A name of its own is for later: until then it is called what its host is, and more of
 * its address where that is taken. */
function nameOf(place: { host: string; port: number; user: string }, names: string[]) {
  const { host, user } = place
  const all = [host, `${user}@${host}`, `${user}@${host}:${place.port}`].map((n) =>
    n.slice(0, longestName),
  )
  return all.find((n) => !names.includes(n)) ?? host.slice(0, longestName)
}

function Where({
  names,
  place,
  save,
}: {
  /** What the other Spaces are called. */
  names: string[]
  /** As it is now; nothing for a new one. */
  place?: Place
  save(place: Place): Promise<unknown>
}) {
  const form = useRef<HTMLFormElement>(null)
  const [host, setHost] = useState(place?.host ?? "")
  const [port, setPort] = useState(String(place?.port ?? 22))
  const [user, setUser] = useState(place?.user ?? "")
  const change = useAct(save)
  const why = change.error ? refusal(change.error) : undefined
  const typed = (set: (value: string) => void) => (value: string) => {
    set(value)
    if (change.error) change.reset()
  }

  useEffect(() => form.current?.querySelector("input")?.focus(), [])

  function submit(event: SubmitEvent) {
    event.preventDefault()
    const to = {
      host: host.trim(),
      // The core says that this is none.
      port: /^\d{1,5}$/.test(port.trim()) ? Number(port) : 0,
      user: user.trim(),
    }
    change.mutate({ ...to, name: nameOf(to, names) })
  }

  return (
    <form ref={form} onSubmit={submit} className="grid grid-cols-[minmax(0,1fr)] gap-3">
      <div className="grid grid-cols-[minmax(0,1fr)_5rem_minmax(0,10rem)_auto] items-end gap-2 max-md:grid-cols-[minmax(0,1fr)_5rem]">
        <Text
          label={m.space_host()}
          value={host}
          set={typed(setHost)}
          aria-invalid={why?.kind === Refusal.HOST || undefined}
          inputMode="url"
        />
        <Text
          label={m.space_port()}
          value={port}
          set={typed(setPort)}
          aria-invalid={why?.kind === Refusal.PORT || undefined}
          inputMode="numeric"
        />
        <Text
          label={m.space_user()}
          value={user}
          set={typed(setUser)}
          aria-invalid={why?.kind === Refusal.USER || undefined}
        />
        <Button type="submit" variant="outline" className="max-md:h-11" disabled={change.isPending}>
          {m.provider_connect()}
        </Button>
      </div>
      {why && <Why reason={why} />}
    </form>
  )
}
