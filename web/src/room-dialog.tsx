import { Seal } from "@letterati/react"
import { useMutation } from "@tanstack/react-query"
import { Link, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { Archive, ChevronDown, X } from "lucide-react"
import { type ReactNode, useId, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { CodingAgent } from "@rpc/letterati/v1/coding_agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { GrantMode } from "@rpc/letterati/v1/spaces_pb"

import { useCodingOpening } from "@/coding-opening"
import { personOf, vendors } from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { api, refreshArchived } from "@/lib/rooms"
import { useSpaces } from "@/lib/spaces"
import { uuid } from "@/lib/uuid"
import { Why } from "@/models"
import { Line, lineOf } from "@/page"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
  DialogTrigger,
} from "@/ui/dialog"
import { Input } from "@/ui/input"

/** As the core counts it. */
const longestTopic = 80

/** What a room is about and who is there, and the button that opens it. */
export function RoomDialog({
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
  const [open, setOpen] = useState(false)
  const shown = people.slice(0, 3)
  const names = people.map((p) => p.name).join(m.list_separator())
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger
        render={
          <Button
            variant="ghost"
            aria-label={m.room_about({ names })}
            className="-mr-2 gap-1 px-2 max-md:h-11 max-md:min-w-11"
          />
        }
      >
        {shown.map((p) => (
          <Seal key={p.id} {...p} size={24} />
        ))}
        {people.length > shown.length && (
          <span className="caption tabular-nums">+{people.length - shown.length}</span>
        )}
        {people.length === 0 && m.room_nobody()}
      </DialogTrigger>
      <DialogContent
        showCloseButton={false}
        className="max-h-[calc(100dvh-2rem)] grid-cols-[minmax(0,1fr)] gap-5 overflow-y-auto sm:max-w-md"
      >
        <DialogTitle className="ui-strong pr-10">{m.room_title()}</DialogTitle>
        <DialogDescription className="sr-only">{m.room_about({ names })}</DialogDescription>
        <DialogClose
          render={
            <Button
              variant="ghost"
              size="icon"
              aria-label={m.dialog_close()}
              className="absolute top-2 right-2 max-md:top-1 max-md:right-1 max-md:size-11"
            />
          }
        >
          <X />
        </DialogClose>
        <Topic key={room.topic} room={room} />
        <People room={room} archived={archived} people={people} agents={agents} />
        {room.codingAgent && <Where coding={room.codingAgent} agents={agents} />}
        {!archived && <PutAway room={room} />}
      </DialogContent>
    </Dialog>
  )
}

/** Changes a room. The core tells all pages of it, except for one that is
 * archived. */
const useChange = <T,>(change: (arg: T) => Promise<unknown>) =>
  useMutation({ mutationFn: change, onSuccess: refreshArchived })

function Topic({ room }: { room: Room }) {
  const id = useId()
  const [topic, setTopic] = useState(room.topic)
  const rename = useChange(() => api.rename({ roomId: room.id, topic: topic.trim() }))
  const changed = !!topic.trim() && topic.trim() !== room.topic
  return (
    <form
      className="grid gap-1.5"
      onSubmit={(e) => {
        e.preventDefault()
        if (changed) rename.mutate(undefined)
      }}
    >
      <label htmlFor={id} className="label text-muted-foreground">
        {m.room_topic()}
      </label>
      <div className="flex gap-2">
        <Input
          id={id}
          value={topic}
          maxLength={longestTopic}
          autoComplete="off"
          className="max-md:h-11"
          onChange={(e) => setTopic(e.target.value)}
        />
        <Button
          type="submit"
          variant="outline"
          className="max-md:h-11"
          disabled={!changed || rename.isPending}
        >
          {m.room_rename()}
        </Button>
      </div>
      {rename.error && <Why reason={{ text: m.models_failed() }} />}
    </form>
  )
}

/** Where a coding agent works, which stays as it is for good. */
function Where({ coding, agents }: { coding: CodingAgent; agents: Agent[] }) {
  const { own, settings, spaceId, spaceName, directory } = coding
  const space = useSpaces().data?.spaces.find((s) => s.id === spaceId)
  const has = space?.grants.find((g) => g.mode === GrantMode.EXCLUSIVE)?.agentId
  // Of whom it was before there is nothing to say.
  const owner = own ? agents.find((a) => a.id === has)?.name : undefined
  return (
    <div className="grid gap-1.5">
      <section aria-label={m.coding_where()} className="border bg-card">
        <Line label={m.coding_space()}>
          {spaceId ? (
            <Link
              to="/admin/spaces/$spaceId"
              params={{ spaceId }}
              className="min-w-0 text-primary underline underline-offset-3 wrap-anywhere max-md:py-3"
            >
              {spaceName}
            </Link>
          ) : (
            <span className="min-w-0 wrap-anywhere">{spaceName}</span>
          )}
        </Line>
        <Line label={m.coding_directory()}>
          <code className="code min-w-0 wrap-anywhere">{directory}</code>
        </Line>
      </section>
      {owner && (
        <p className="caption text-pretty text-muted-foreground">
          {(settings?.free ? m.coding_own_free : m.coding_own)({
            agent: owner,
            name: personOf(coding).name,
          })}
        </p>
      )}
    </div>
  )
}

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
  const remove = useChange((agentId: string) => api.remove({ roomId: room.id, agentId }))
  const invite = useChange((agentId: string) => api.invite({ roomId: room.id, agentId }))
  const { codingAgent: coding, members } = room
  // Without its Space the room is only there to be read.
  const over = !!coding && !coding.spaceId
  const others = agents.filter(
    (a) => a.awake && !a.dormantSince && !over && !people.some((p) => p.id === a.id),
  )
  // A coding agent has room for one, and stays as long as the room does.
  const full = !!coding && members.length > 0
  const busy = remove.isPending || invite.isPending
  return (
    <>
      <List title={m.room_who()}>
        {people.length === 0 && <li className="ui px-3 py-3">{m.room_nobody()}</li>}
        {people.map((p) => (
          <li key={p.id} className="border-t first:border-t-0">
            <Someone person={p} away={!!agents.find((a) => a.id === p.id)?.dormantSince}>
              {asked !== p.id && p.id !== coding?.id && (
                <Button
                  variant="ghost"
                  className="max-md:h-11"
                  aria-label={m.room_remove_name({ name: p.name })}
                  disabled={busy}
                  onClick={() => setAsked(p.id)}
                >
                  {m.room_remove()}
                </Button>
              )}
            </Someone>
            {asked === p.id && (
              <div className="grid gap-3 px-3 pb-3">
                <p className="ui">{m.room_remove_ask({ name: p.name })}</p>
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="destructive"
                    className="max-md:h-11"
                    disabled={busy}
                    onClick={() => remove.mutate(p.id, { onSuccess: () => setAsked(undefined) })}
                  >
                    {m.room_remove_name({ name: p.name })}
                  </Button>
                  <Button
                    variant="ghost"
                    className="max-md:h-11"
                    onClick={() => setAsked(undefined)}
                  >
                    {m.room_keep()}
                  </Button>
                </div>
              </div>
            )}
          </li>
        ))}
      </List>
      {!full && others.length > 0 && (
        <List title={m.room_others()}>
          {others.map((a) => (
            <li key={a.id} className="border-t first:border-t-0">
              <Someone person={a}>
                <Button
                  variant="outline"
                  className="max-md:h-11"
                  aria-label={m.room_invite_name({ name: a.name })}
                  disabled={busy}
                  onClick={() => invite.mutate(a.id)}
                >
                  {m.room_invite()}
                </Button>
              </Someone>
            </li>
          ))}
        </List>
      )}
      {(remove.error || invite.error) && <Why reason={{ text: m.models_failed() }} />}
      {!over && <Programs room={room} archived={archived} full={full && others.length > 0} />}
    </>
  )
}

/** The coding agents that can be brought in, or why none can. */
function Programs({
  room: { id, codingAgent: coding, members },
  archived,
  full,
}: {
  room: Room
  archived: boolean
  /** There are agents who cannot come either. */
  full: boolean
}) {
  const [chosen, setChosen] = useState<string>()
  const machines = !!useSpaces().data?.spaces.length
  // One works on a machine, and without any it is not spoken of.
  if (!machines && !coding) return null
  const why = coding
    ? full
      ? m.coding_full({ name: personOf(coding).name })
      : m.coding_only_one()
    : members.length > 1
      ? m.coding_no_room()
      : archived && m.coding_archived()
  if (why) return <p className="caption -mt-2 text-pretty text-muted-foreground">{why}</p>
  return (
    <List title={m.coding_which()}>
      {Object.values(vendors).map((who) => {
        const open = chosen === who.id
        return (
          <li key={who.id} className="border-t first:border-t-0">
            <button
              type="button"
              aria-expanded={open}
              className="block w-full outline-none hover:bg-accent focus-visible:bg-accent"
              onClick={() => setChosen(open ? undefined : who.id)}
            >
              <Someone person={who}>
                <ChevronDown className={cn("size-4 text-muted-foreground", open && "rotate-180")} />
              </Someone>
            </button>
            {open && <Bring vendor={who.id} room={id} />}
          </li>
        )
      })}
    </List>
  )
}

/** Where one is going to work and with what, and the button that brings it in.
 * The page is another one as soon as it is there. */
function Bring({ vendor, room }: { vendor: string; room: string }) {
  // Should only the core's answer be lost, the next try is for the same one.
  const [id] = useState(uuid)
  const [failed, setFailed] = useState<string>()
  const [busy, setBusy] = useState(false)
  const coding = useCodingOpening(vendor, undefined, () => setFailed(undefined))!
  async function bring() {
    setBusy(true)
    setFailed(undefined)
    const { opened, failed: why } = await coding.invite(id, room)
    setFailed(why)
    if (!opened) setBusy(false)
  }
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2 px-4.5 pb-4">
      <output className="ui text-pretty wrap-anywhere text-muted-foreground">{coding.where}</output>
      {/* What stands at the edge is the words, not the buttons round them. */}
      <div className="-mx-2 flex flex-wrap items-center">{coding.tools}</div>
      {failed && <Why reason={{ text: failed }} />}
      <Button
        className="justify-self-start max-md:h-11"
        disabled={busy}
        onClick={() => void bring()}
      >
        {m.room_invite_name({ name: vendors[vendor]!.name })}
      </Button>
    </div>
  )
}

const List = ({ title, children }: { title: string; children: ReactNode }) => {
  const id = useId()
  return (
    <section className="grid gap-1.5">
      <h2 id={id} className="label text-muted-foreground">
        {title}
      </h2>
      <ul aria-labelledby={id} className="border bg-card">
        {children}
      </ul>
    </section>
  )
}

const Someone = ({
  person,
  away = false,
  children,
}: {
  person: Person
  /** The user has parted from it for a time. */
  away?: boolean
  children: ReactNode
}) => (
  <div className={`${lineOf} flex-nowrap px-3`}>
    <span className="flex min-w-0 items-center gap-2.5">
      <Seal name={person.name} hue={person.hue} mark={person.mark} size={24} />
      <span className="grid min-w-0">
        <span className="truncate">{person.name}</span>
        {away && <span className="caption text-muted-foreground">{m.agent_parted()}</span>}
      </span>
    </span>
    {children}
  </div>
)

/** It comes back with the next word, so nobody is asked first. */
function PutAway({ room }: { room: Room }) {
  const navigate = useNavigate()
  // This may be gone before the core has answered, since the room is archived
  // by then, so what comes after is a part of it.
  const archive = useChange(async () => {
    await api.archive({ roomId: room.id })
    await navigate({ to: "/" })
  })
  return (
    <div className="grid justify-items-start gap-1.5">
      <Button
        variant="outline"
        className="max-md:h-11"
        disabled={archive.isPending}
        onClick={() => archive.mutate(undefined)}
      >
        <Archive />
        {m.room_archive()}
      </Button>
      <p className="caption text-muted-foreground">
        {room.codingAgent ? m.coding_archive_note() : m.room_archive_note()}
      </p>
      {archive.error && <Why reason={{ text: m.models_failed() }} />}
    </div>
  )
}
