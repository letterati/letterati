import { Code, ConnectError } from "@connectrpc/connect"
import { Seal } from "@letterati/react"
import { useMutation } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { Archive, ChevronDown, Ellipsis, Pencil, Plus, UserMinus } from "lucide-react"
import { type ReactNode, useEffect, useRef, useState } from "react"

import { PutBack, useArchive } from "@/archive"
import { Opens, Part, pressable, tall, Together } from "@/aside-part"
import { Approvals } from "@/coding-approvals"
import { Context } from "@/coding-context"
import { useCodingOpening } from "@/coding-opening"
import { Place, usePlace } from "@/coding-place"
import { Quota } from "@/coding-quota"
import { AskingMenu, ModelMenu } from "@/coding-settings"
import { Tasks } from "@/coding-tasks"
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
import { fromHome, whole } from "@/lib/path"
import { portraitOf } from "@/lib/portrait"
import { api, refreshArchived } from "@/lib/rooms"
import { useSpaces } from "@/lib/spaces"
import type { StepAt } from "@/lib/steps"
import { uuid } from "@/lib/uuid"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import { Away } from "@/pausing"
import { Topic as TopicField } from "@/room-actions"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { CodingAgent } from "@rpc/letterati/v1/coding_agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { GrantMode, type Space } from "@rpc/letterati/v1/spaces_pb"
import { Button } from "@/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/ui/tooltip"

/** What a room is about, who is there, and what its coding agent works with and
 * where. Each thing says what it is now in one line, and opens to be changed. */
export function Details({
  room,
  archived,
  people,
  agents,
  shown,
  toStep,
  toAgent,
}: {
  room: Room
  archived: boolean
  people: Person[]
  agents: Agent[]
  shown: boolean
  /** Shows a step among the others of its turn. */
  toStep(place: StepAt): void
  toAgent(place: StepAt): void
}) {
  const { codingAgent, formerCodingAgents } = room
  return (
    <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
      {codingAgent && codingAgent.tasks.length > 0 && (
        <Together>
          <Tasks room={room.id} tasks={codingAgent.tasks} toStep={toStep} toAgent={toAgent} />
        </Together>
      )}
      {codingAgent?.context && (
        <Together>
          <Context
            room={room.id}
            archived={archived}
            coding={codingAgent}
            context={codingAgent.context}
          />
        </Together>
      )}
      {codingAgent?.spaceId && <Quota room={room.id} coding={codingAgent} shown={shown} />}
      <Together>
        <Topic room={room} />
        <Where room={room} />
        {/* Without its Space it works no more, and there is nothing to choose. */}
        {codingAgent?.spaceId && <Works room={room.id} coding={codingAgent} shown={shown} />}
        <Owner room={room} agents={agents} />
      </Together>
      <Together>
        <People room={room} archived={archived} people={people} agents={agents} />
      </Together>
      <Together>
        {(codingAgent || formerCodingAgents.length > 0) && (
          <Approvals
            room={room.id}
            waiting={codingAgent?.requests.map(({ id }) => id).join() ?? ""}
            shown={shown}
            toStep={toStep}
          />
        )}
        {archived ? <PutBack room={room.id} /> : <PutAway room={room} />}
      </Together>
    </div>
  )
}

/** What is pressed there and shows only an icon. */
const small =
  "-mr-1.5 text-muted-foreground max-md:-mr-3.5 max-md:size-11 pointer-coarse:-mr-3.5 pointer-coarse:size-11"

/** Changes a room. The core tells all pages of it, except for one that is
 * archived. */
const useChange = <T,>(change: (arg: T) => Promise<unknown>) =>
  useMutation({ mutationFn: change, onSuccess: refreshArchived })

/** One thing there is to know of a room, and what it is. */
const Fact = ({ name, children }: { name: ReactNode; children: ReactNode }) => (
  <div className="ui flex min-h-9 items-center justify-between gap-4 max-md:min-h-11 pointer-coarse:min-h-11">
    <span className="shrink-0 text-muted-foreground">{name}</span>
    {children}
  </div>
)

function Topic({ room }: { room: Room }) {
  const [renaming, setRenaming] = useState(false)
  const rename = useChange((topic: string) => api.rename({ roomId: room.id, topic }))
  const field = useRef<HTMLInputElement>(null)
  const line = useRef<HTMLButtonElement>(null)
  /** Whether the keyboard is to go on from the line, once that is there again. */
  const back = useRef(false)
  useEffect(() => {
    if (renaming) field.current?.focus()
    else if (back.current) line.current?.focus()
    back.current = false
  }, [renaming])
  const topic = rename.isPending ? rename.variables : room.topic
  const name = <span className="shrink-0 text-muted-foreground">{m.room_topic()}</span>
  return (
    <div>
      {renaming ? (
        <div className={cn(pressable, "gap-4 bg-card ring-2 ring-ring ring-inset hover:bg-card")}>
          {name}
          <TopicField
            of={room.topic}
            field={field}
            done={(to, byKey) => {
              back.current = byKey
              setRenaming(false)
              if (to) rename.mutate(to)
            }}
          />
        </div>
      ) : (
        <button
          ref={line}
          type="button"
          title={topic}
          className={cn(pressable, "gap-4")}
          onClick={() => setRenaming(true)}
        >
          {name}
          <span className="flex min-w-0 flex-1 items-center justify-end gap-2">
            <span className="truncate">{topic}</span>
            <Pencil className="size-3.5 shrink-0 text-muted-foreground" />
          </span>
        </button>
      )}
      {rename.error && <Why reason={{ text: m.models_failed() }} />}
    </div>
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
    <Seal {...portraitOf(person)} size={28} />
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
  const [inviting, setInviting] = useState(false)
  const remove = useChange((memberId: string) => api.remove({ roomId: room.id, memberId }))
  const { codingAgent } = room
  const guests = useGuests({ room, archived, people, agents })
  return (
    <Part
      title={m.room_who()}
      beside={
        guests && (
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-label={m.room_invite()}
                  aria-expanded={inviting}
                  className={small}
                  onClick={() => setInviting(!inviting)}
                />
              }
            >
              <Plus />
            </TooltipTrigger>
            <TooltipContent>{m.room_invite()}</TooltipContent>
          </Tooltip>
        )
      }
    >
      {people.length === 0 && <p className="ui">{m.room_nobody()}</p>}
      <ul aria-label={m.room_who()} className="grid grid-cols-[minmax(0,1fr)]">
        {people.map((p) => (
          <li key={p.id}>
            <Someone person={p} agent={agents.find((a) => a.id === p.id)}>
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label={m.room_member_more({ name: p.name })}
                      className={small}
                    />
                  }
                >
                  <Ellipsis />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="w-auto min-w-32">
                  <DropdownMenuItem
                    disabled={remove.isPending}
                    className={tall}
                    onClick={() => setAsked(p.id)}
                  >
                    <UserMinus />
                    {m.room_remove()}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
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
      {inviting && guests && <Invite room={room} guests={guests} done={() => setInviting(false)} />}
    </Part>
  )
}

interface Guests {
  /** The agents that can come. */
  comes: Agent[]
  /** Whether a coding agent can. */
  programs: boolean
  /** Why others cannot. */
  why: string
}

/** Who can be brought in, and why others cannot. Nothing where neither is to be told. */
function useGuests({
  room,
  archived,
  people,
  agents,
}: {
  room: Room
  archived: boolean
  people: Person[]
  agents: Agent[]
}): Guests | undefined {
  const { codingAgent, members } = room
  const spaces = useSpaces().data?.spaces
  const machines = !!spaces?.length
  // Without its Space the room is only there to be read.
  if (codingAgent && !codingAgent.spaceId) return undefined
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
  return comes.length > 0 || programs || why ? { comes, programs, why } : undefined
}

/** Brings somebody in. */
function Invite({
  room,
  guests: { comes, programs, why },
  done,
}: {
  room: Room
  guests: Guests
  done(): void
}) {
  const invite = useChange((agentId: string) => api.invite({ roomId: room.id, agentId }))
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-1 border-t pt-1.5 pb-1">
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
                  onClick={() => invite.mutate(a.id, { onSuccess: done })}
                >
                  {m.room_invite()}
                </Button>
              </Someone>
            </li>
          ))}
        </ul>
      )}
      {programs && <Programs room={room} />}
      {why && <p className="remark py-1 text-pretty text-muted-foreground">{why}</p>}
      {invite.error && <Why reason={{ text: m.models_failed() }} />}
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
        <p className="remark text-pretty text-muted-foreground">{m.room_place_once()}</p>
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

const isFree = (room: Room, spaces: Space[]) => !room.place?.spaceId && offered(spaces).length > 0

/** Where a room works, which stays as it is while its Space is there. */
function Where({ room }: { room: Room }) {
  const { place } = room
  const spaces = useSpaces().data?.spaces ?? []
  const user = spaces.find((s) => s.id === place?.spaceId)?.place?.user
  return (
    <>
      {place && (
        <>
          <Fact name={m.coding_space()}>
            {place.spaceId ? (
              <Link
                to="/admin/spaces/$spaceId"
                params={{ spaceId: place.spaceId }}
                className="min-w-0 truncate underline decoration-border underline-offset-3 outline-none hover:decoration-current focus-visible:ring-2 focus-visible:ring-ring max-md:py-2.5"
              >
                {place.spaceName}
              </Link>
            ) : (
              <span className="min-w-0 text-right wrap-anywhere">
                {m.room_place_gone({ space: place.spaceName })}
              </span>
            )}
          </Fact>
          <Fact name={m.coding_directory()}>
            <code title={place.directory} className="code min-w-0 text-right wrap-anywhere">
              {fromHome(place.directory, user)}
            </code>
          </Fact>
        </>
      )}
      {/* Without a machine of the user's there is nothing to say of it. */}
      {isFree(room, spaces) && <SetPlace room={room} />}
    </>
  )
}

/** Whose Space the room works in, where an agent has it to itself. */
function Owner({ room: { place, codingAgent: program }, agents }: { room: Room; agents: Agent[] }) {
  const has = useSpaces()
    .data?.spaces.find((s) => s.id === place?.spaceId)
    ?.grants.find((g) => g.mode === GrantMode.EXCLUSIVE)?.agentId
  // Of whom it was before there is nothing to say.
  const owner = agents.find((a) => a.id === has)?.name
  if (!owner) return null
  return (
    <p className="remark pt-1 pb-1.5 text-pretty text-muted-foreground">
      {program?.own && program.settings?.free
        ? m.coding_own_free({ agent: owner, name: personOf(program).name })
        : m.coding_own({ agent: owner })}
    </p>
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
      <Fact name={m.coding_where()}>
        <Button
          variant="ghost"
          className={cn("-mr-2 px-2 font-normal", tall)}
          onClick={() => {
            setOpen(true)
            setPlacing(true)
          }}
        >
          {m.room_place_set()}
          <Opens open={false} />
        </Button>
      </Fact>
    )
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2 pb-2">
      <span className="ui flex min-h-9 items-center text-muted-foreground">{m.coding_where()}</span>
      <div className="-mx-2 flex">
        <Place place={place} wrong={wrong} changed={changed} open={placing} setOpen={setPlacing} />
      </div>
      <div className="remark text-pretty text-muted-foreground">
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
  /** In an agent's own Space nobody is asked and nobody chooses: it asks only where
   * the machine does not let it do without. */
  const asks = !(own && applies.free)
  const foot = "remark shrink-0 border-t px-3 py-2 text-pretty text-muted-foreground"
  const from = <p className={foot}>{m.coding_next_turn()}</p>
  // There is room for all of it, or it opens upwards.
  const stands = { below: 416, align: "end" } as const
  return (
    <>
      <Fact name={<span aria-hidden>{m.coding_model()}</span>}>
        <span className="-mr-2 flex min-w-0">
          <ModelMenu
            {...stands}
            whole
            vendor={vendor}
            settings={applies}
            choose={choose}
            offer={offer}
          >
            {error && <p className={foot}>{m.coding_models_failed()}</p>}
            {from}
          </ModelMenu>
        </span>
      </Fact>
      {asks && (
        <Fact name={<span aria-hidden>{m.coding_asking()}</span>}>
          <span className="-mr-2 flex min-w-0">
            <AskingMenu
              {...stands}
              warns
              vendor={vendor}
              free={applies.free}
              fixed={own}
              notFree={standing?.notFree}
              user={user}
              choose={(free) => choose({ ...applies, free })}
            >
              {from}
            </AskingMenu>
          </span>
        </Fact>
      )}
      {change.error && (
        <Why reason={{ text: m.coding_change_failed({ why: whyNot(change.error, name) }) }} />
      )}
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

function PutAway({ room }: { room: Room }) {
  const { archive, pending, failed, dialog } = useArchive(room)
  return (
    <div>
      <button type="button" className={pressable} disabled={pending} onClick={archive}>
        <Archive className="size-4 text-muted-foreground" />
        {m.room_archive()}
      </button>
      {failed && <Why reason={{ text: m.models_failed() }} />}
      {dialog}
    </div>
  )
}
