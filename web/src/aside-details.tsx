import { Code, ConnectError } from "@connectrpc/connect"
import { Seal } from "@letterati/react"
import { useMutation } from "@tanstack/react-query"
import { Link, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { Archive, ChevronDown, Folder, Plus } from "lucide-react"
import { type ReactNode, useId, useState } from "react"

import { useCodingOpening } from "@/coding-opening"
import { Place, usePlace } from "@/coding-place"
import { Asking, ModelChoice } from "@/coding-settings"
import { isHere } from "@/lib/agents"
import {
  api as coding,
  asConfigured,
  choices,
  nameOf,
  offered,
  personOf,
  remembered,
  type Settings,
  isMissing,
  useStanding,
  vendors,
} from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { api, refreshArchived } from "@/lib/rooms"
import { whole } from "@/lib/path"
import { useSpaces } from "@/lib/spaces"
import { isAlive, useTerminals } from "@/lib/terminals"
import { uuid } from "@/lib/uuid"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import { Away } from "@/pausing"
import { Confirm } from "@/terminal-parts"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { CodingAgent } from "@rpc/letterati/v1/coding_agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { GrantMode } from "@rpc/letterati/v1/spaces_pb"
import { Button } from "@/ui/button"
import { Input } from "@/ui/input"

/** As the core counts it. */
const longestTopic = 80

/** What a room is about, who is there, and what its coding agent works with and
 * where. */
export function Details({
  room,
  archived,
  people,
  agents,
  shown,
}: {
  room: Room
  archived: boolean
  people: Person[]
  agents: Agent[]
  shown: boolean
}) {
  const { codingAgent } = room
  return (
    <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
      <Topic key={room.topic} room={room} />
      <People room={room} archived={archived} people={people} agents={agents} />
      <Where room={room} agents={agents} />
      {/* Without its Space it works no more, and there is nothing to choose. */}
      {codingAgent?.spaceId && <Works room={room.id} coding={codingAgent} shown={shown} />}
      {!archived && <PutAway room={room} />}
    </div>
  )
}

const tall = "max-md:h-11 pointer-coarse:h-11"

const Part = ({ title, children }: { title: string; children: ReactNode }) => {
  const id = useId()
  return (
    <section
      aria-labelledby={id}
      className="grid grid-cols-[minmax(0,1fr)] gap-2 border-b px-4 py-4 last:border-b-0"
    >
      <h3 id={id} className="label text-muted-foreground">
        {title}
      </h3>
      {children}
    </section>
  )
}

/** Changes a room. The core tells all pages of it, except for one that is
 * archived. */
const useChange = <T,>(change: (arg: T) => Promise<unknown>) =>
  useMutation({ mutationFn: change, onSuccess: refreshArchived })

function Topic({ room }: { room: Room }) {
  const [topic, setTopic] = useState(room.topic)
  const rename = useChange(() => api.rename({ roomId: room.id, topic: topic.trim() }))
  const changed = !!topic.trim() && topic.trim() !== room.topic
  return (
    <Part title={m.room_topic()}>
      <form
        className="flex gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          if (changed) rename.mutate(undefined)
        }}
      >
        <Input
          aria-label={m.room_topic()}
          value={topic}
          maxLength={longestTopic}
          autoComplete="off"
          className={tall}
          onChange={(e) => setTopic(e.target.value)}
        />
        <Button
          type="submit"
          variant="outline"
          className={tall}
          disabled={!changed || rename.isPending}
        >
          {m.room_rename()}
        </Button>
      </form>
      {rename.error && <Why reason={{ text: m.models_failed() }} />}
    </Part>
  )
}

const Someone = ({
  person,
  agent,
  children,
}: {
  person: Person
  agent?: Agent
  children?: ReactNode
}) => (
  <div className="ui flex min-h-10 items-center gap-2.5 max-md:min-h-12">
    <Seal name={person.name} hue={person.hue} mark={person.mark} size={28} />
    <span className="grid min-w-0 flex-1 text-left">
      <span className="truncate">{person.name}</span>
      {agent && <Away agent={agent} />}
    </span>
    {children}
  </div>
)

function People({
  room,
  archived,
  people,
  agents,
}: {
  room: Room
  archived: boolean
  people: Person[]
  agents: Agent[]
}) {
  const [asked, setAsked] = useState<string>()
  const remove = useChange((memberId: string) => api.remove({ roomId: room.id, memberId }))
  const { codingAgent } = room
  return (
    <Part title={m.room_who()}>
      {people.length === 0 && <p className="ui">{m.room_nobody()}</p>}
      <ul aria-label={m.room_who()} className="grid grid-cols-[minmax(0,1fr)]">
        {people.map((p) => (
          <li key={p.id}>
            <Someone person={p} agent={agents.find((a) => a.id === p.id)}>
              {asked !== p.id && (
                <Button
                  variant="ghost"
                  size="sm"
                  className={cn("-mr-2 text-muted-foreground", tall)}
                  aria-label={m.room_remove_name({ name: p.name })}
                  disabled={remove.isPending}
                  onClick={() => setAsked(p.id)}
                >
                  {m.room_remove()}
                </Button>
              )}
            </Someone>
            {asked === p.id && (
              <div className="grid gap-3 pt-1 pb-3">
                <p className="ui text-pretty">
                  {(p.id === codingAgent?.id ? m.coding_remove_ask : m.room_remove_ask)({
                    name: p.name,
                  })}
                </p>
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="destructive"
                    className={tall}
                    disabled={remove.isPending}
                    onClick={() => remove.mutate(p.id, { onSuccess: () => setAsked(undefined) })}
                  >
                    {m.room_remove_name({ name: p.name })}
                  </Button>
                  <Button variant="ghost" className={tall} onClick={() => setAsked(undefined)}>
                    {m.room_keep()}
                  </Button>
                </div>
              </div>
            )}
          </li>
        ))}
      </ul>
      {remove.error && <Why reason={{ text: m.models_failed() }} />}
      <Invite room={room} archived={archived} people={people} agents={agents} />
    </Part>
  )
}

/** Who can be brought in, once one wants to, or why nobody can. */
function Invite({
  room,
  archived,
  people,
  agents,
}: {
  room: Room
  archived: boolean
  people: Person[]
  agents: Agent[]
}) {
  const { id, codingAgent, members } = room
  const [open, setOpen] = useState(false)
  const invite = useChange((agentId: string) => api.invite({ roomId: id, agentId }))
  const spaces = useSpaces().data?.spaces
  const machines = !!spaces?.length
  // Without its Space the room is only there to be read.
  if (codingAgent && !codingAgent.spaceId) return null
  // Beside a coding agent there is room for one.
  const full = !!codingAgent && members.length > 0
  const others = agents.filter((a) => isHere(a) && !people.some((p) => p.id === a.id))
  const comes = full ? [] : others
  // One works on a machine, and without any it is not spoken of.
  const why = codingAgent
    ? full && others.length > 0
      ? m.coding_full({ name: personOf(codingAgent).name })
      : m.coding_only_one()
    : !machines
      ? ""
      : members.length > 1
        ? m.coding_no_room()
        : archived
          ? m.coding_archived()
          : ""
  // In a Space that an agent has to itself, only that one brings a coding agent.
  const own =
    !!room.place?.spaceId && offered(spaces ?? []).every((s) => s.id !== room.place!.spaceId)
  const programs = machines && !codingAgent && !why && !own
  const note = why && <p className="caption text-pretty text-muted-foreground">{why}</p>
  if (comes.length === 0 && !programs) return note
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
      <Button
        variant="outline"
        size="sm"
        aria-expanded={open}
        className={cn("justify-self-start", tall)}
        onClick={() => setOpen(!open)}
      >
        <Plus />
        {m.room_invite()}
      </Button>
      {open && (
        <>
          {comes.length > 0 && (
            <ul aria-label={m.room_others()} className="grid grid-cols-[minmax(0,1fr)]">
              {comes.map((a) => (
                <li key={a.id}>
                  <Someone person={a}>
                    <Button
                      variant="outline"
                      size="sm"
                      className={tall}
                      aria-label={m.room_invite_name({ name: a.name })}
                      disabled={invite.isPending}
                      onClick={() => invite.mutate(a.id)}
                    >
                      {m.room_invite()}
                    </Button>
                  </Someone>
                </li>
              ))}
            </ul>
          )}
          {programs && <Programs room={room} />}
          {note}
          {invite.error && <Why reason={{ text: m.models_failed() }} />}
        </>
      )}
    </div>
  )
}

/** The coding agents that can be brought in. */
function Programs({ room }: { room: Room }) {
  const [chosen, setChosen] = useState<string>()
  return (
    <ul aria-label={m.coding_which()} className="grid grid-cols-[minmax(0,1fr)]">
      {Object.values(vendors).map((who) => {
        const open = chosen === who.id
        return (
          <li key={who.id}>
            <button
              type="button"
              aria-expanded={open}
              className="-mx-2 block w-[calc(100%+1rem)] px-2 outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
              onClick={() => setChosen(open ? undefined : who.id)}
            >
              <Someone person={who}>
                <ChevronDown className={cn("size-4 text-muted-foreground", open && "rotate-180")} />
              </Someone>
            </button>
            {open && <Bring vendor={who.id} room={room} />}
          </li>
        )
      })}
    </ul>
  )
}

/** Where one is going to work and with what, and the button that brings it in.
 * The page is another one as soon as it is there. */
function Bring({ vendor, room }: { vendor: string; room: Room }) {
  // Should only the core's answer be lost, the next try is for the same one.
  const [id] = useState(uuid)
  const [failed, setFailed] = useState<string>()
  const [busy, setBusy] = useState(false)
  const place = room.place?.spaceId ? room.place : undefined
  const opening = useCodingOpening(vendor, () => setFailed(undefined), place)!
  async function bring() {
    setBusy(true)
    setFailed(undefined)
    const { opened, failed: why } = await opening.invite(id, room.id)
    setFailed(why)
    if (!opened) setBusy(false)
  }
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2 pt-1 pb-3">
      <output className="ui text-pretty wrap-anywhere text-muted-foreground">
        {opening.where}
      </output>
      {/* What stands at the edge is the words, not the buttons round them. */}
      <div className="-mx-2 flex flex-wrap items-center">{opening.tools}</div>
      {!place && opening.clear && (
        <p className="caption text-pretty text-muted-foreground">{m.room_place_once()}</p>
      )}
      {failed && <Why reason={{ text: failed }} />}
      <Button
        className={cn("justify-self-start", tall)}
        disabled={busy}
        onClick={() => void bring()}
      >
        {m.room_invite_name({ name: vendors[vendor]!.name })}
      </Button>
    </div>
  )
}

const Fact = ({ name, children }: { name: string; children: ReactNode }) => (
  <div className="ui flex min-h-8 items-baseline justify-between gap-4 py-1">
    <dt className="shrink-0 text-muted-foreground">{name}</dt>
    <dd className="min-w-0 text-right wrap-anywhere">{children}</dd>
  </div>
)

/** Where a room works, which stays as it is while its Space is there. */
function Where({ room, agents }: { room: Room; agents: Agent[] }) {
  const { place, codingAgent: program } = room
  const spaces = useSpaces().data?.spaces
  const has = spaces
    ?.find((s) => s.id === place?.spaceId)
    ?.grants.find((g) => g.mode === GrantMode.EXCLUSIVE)?.agentId
  // Of whom it was before there is nothing to say.
  const owner = agents.find((a) => a.id === has)?.name
  // Without a machine of the user's there is nothing to say of it.
  const free = !place?.spaceId && offered(spaces ?? []).length > 0
  if (!place && !free) return null
  return (
    <Part title={m.coding_where()}>
      {place && (
        <dl>
          <Fact name={m.coding_space()}>
            {place.spaceId ? (
              <Link
                to="/admin/spaces/$spaceId"
                params={{ spaceId: place.spaceId }}
                className="text-primary underline underline-offset-3 max-md:inline-block max-md:py-2"
              >
                {place.spaceName}
              </Link>
            ) : (
              m.room_place_gone({ space: place.spaceName })
            )}
          </Fact>
          <Fact name={m.coding_directory()}>
            <code className="code">{place.directory}</code>
          </Fact>
        </dl>
      )}
      {place && owner && (
        <p className="caption text-pretty text-muted-foreground">
          {program?.own && program.settings?.free
            ? m.coding_own_free({ agent: owner, name: personOf(program).name })
            : m.coding_own({ agent: owner })}
        </p>
      )}
      {free && <SetPlace room={room} />}
    </Part>
  )
}

/** Says where a room works, which can be done only once. */
function SetPlace({ room }: { room: Room }) {
  const [open, setOpen] = useState(false)
  const [placing, setPlacing] = useState(false)
  const [wrong, setWrong] = useState<string>()
  const place = usePlace(undefined, { alone: true })
  const { codingAgent: gone } = room
  const directory = place.directory.trim()
  const set = useMutation({
    mutationFn: () => api.setPlace({ roomId: room.id, spaceId: place.space!.id, directory }),
    // Of an archived one nobody tells the page.
    onSuccess: refreshArchived,
    onError: (error) => isMissing(error) && wrongly(m.coding_directory_missing()),
  })
  function wrongly(why: string) {
    setWrong(why)
    // There it can be put right.
    setPlacing(true)
  }
  const changed = () => {
    setWrong(undefined)
    set.reset()
  }
  if (!open)
    return (
      <Button
        variant="outline"
        size="sm"
        className={cn("justify-self-start", tall)}
        onClick={() => {
          setOpen(true)
          setPlacing(true)
        }}
      >
        <Folder />
        {m.room_place_set()}
      </Button>
    )
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
      <div className="-mx-2 flex">
        <Place place={place} wrong={wrong} changed={changed} open={placing} setOpen={setPlacing} />
      </div>
      <div className="caption text-pretty text-muted-foreground">
        <p>{m.room_place_once()}</p>
        {gone && <p>{m.room_place_leaves({ name: personOf(gone).name })}</p>}
      </div>
      {set.error && !wrong && (
        <Why
          reason={{
            text:
              ConnectError.from(set.error).code === Code.FailedPrecondition
                ? m.coding_not_opened()
                : m.models_failed(),
          }}
        />
      )}
      <div className="flex flex-wrap gap-2">
        <Button
          className={tall}
          disabled={!place.ready || !directory || set.isPending}
          onClick={() => (whole(directory) ? set.mutate() : wrongly(m.coding_directory_whole()))}
        >
          {m.room_place_confirm()}
        </Button>
        <Button variant="ghost" className={tall} onClick={() => setOpen(false)}>
          {m.room_place_later()}
        </Button>
      </div>
    </div>
  )
}

/** What it works with. The machine is asked what there is to choose from once one
 * sees this. */
function Works({
  room,
  coding: agent,
  shown,
}: {
  room: string
  coding: CodingAgent
  shown: boolean
}) {
  const { vendor, spaceId, settings, own } = agent
  const known = remembered(choices.use(), spaceId, nameOf(vendor), settings?.model ?? "")
  const { standing, error } = useStanding(room, agent, shown)
  const user = useSpaces().data?.spaces.find((s) => s.id === spaceId)?.place?.user
  const change = useMutation({
    mutationFn: ({ model, effort, free }: Settings) =>
      coding.changeCodingAgent({ roomId: room, settings: { model, effort, free } }),
    // What was there as one chose.
    onMutate: () => settings,
    // Of an archived one nobody tells the page.
    onSuccess: refreshArchived,
  })
  // Until the core tells of it, what was chosen last is shown.
  const waits = change.isPending || (change.isSuccess && change.context === settings)
  const applies = (waits && change.variables) || (settings ?? asConfigured)
  // Where nothing was found out, what is known is all there is.
  const offer = standing?.models.length ? standing : known
  const { name } = personOf(agent)
  const choose = (to: Settings) => change.mutate(to)
  const box = "border bg-popover"
  /** In an agent's own Space nobody is asked and nobody chooses: it asks only where
   * the machine does not let it do without. */
  const asks = !(own && applies.free)
  /** Said where it was tried. */
  const failed = change.error && (
    <Why reason={{ text: m.coding_change_failed({ why: whyNot(change.error, name) }) }} />
  )
  const ofAsking = !!change.variables?.free !== !!change.context?.free
  return (
    <>
      {/* It stands first, since the models are more once the machine has answered:
          nothing one is about to press is to move away. */}
      {asks && (
        <Part title={m.coding_asking()}>
          <div className={box}>
            <Asking
              vendor={vendor}
              free={applies.free}
              fixed={own}
              notFree={standing?.notFree}
              user={user}
              choose={(free) => choose({ ...applies, free })}
            />
          </div>
          {ofAsking && failed}
        </Part>
      )}
      <Part title={m.coding_model()}>
        <div className={cn(box, "flex max-h-88 flex-col")}>
          <ModelChoice vendor={vendor} settings={applies} choose={choose} offer={offer} open />
        </div>
        {error && <p className="ui text-muted-foreground">{m.coding_models_failed()}</p>}
        {!ofAsking && failed}
        <p className="caption text-muted-foreground">{m.coding_next_turn()}</p>
      </Part>
    </>
  )
}

/** Why something else could not be chosen, as far as that is known. */
function whyNot(error: unknown, name: string) {
  const { code } = ConnectError.from(error)
  if (code === Code.InvalidArgument) return m.coding_change_refused({ name })
  if (code === Code.NotFound) return m.coding_change_gone({ name })
  return m.coding_change_lost()
}

/** It comes back with the next word, so nobody is asked first. */
function PutAway({ room }: { room: Room }) {
  const navigate = useNavigate()
  // This may be gone before the core has answered, since the room is archived
  // by then, so what comes after is a part of it.
  const archive = useChange(async () => {
    await api.archive({ roomId: room.id })
    await navigate({ to: "/" })
  })
  const terminals = useTerminals(room.id, !!room.place?.spaceId)
  const [asking, setAsking] = useState(false)
  const running = terminals.data?.filter(isAlive).length ?? 0
  return (
    <div className="grid justify-items-start gap-1.5 px-4 py-4">
      <Button
        variant="outline"
        className={tall}
        disabled={archive.isPending}
        onClick={() => (running > 0 ? setAsking(true) : archive.mutate(undefined))}
      >
        <Archive />
        {m.room_archive()}
      </Button>
      <p className="caption text-muted-foreground">
        {room.codingAgent ? m.coding_archive_note() : m.room_archive_note()}
      </p>
      {archive.error && <Why reason={{ text: m.models_failed() }} />}
      <Confirm
        open={asking}
        title={m.room_archive_ask()}
        text={m.terminal_archive_text({ count: running })}
        yes={m.room_archive()}
        failed={m.models_failed()}
        act={() => archive.mutateAsync(undefined)}
        close={() => setAsking(false)}
      />
    </div>
  )
}
