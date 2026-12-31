import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Seal } from "@letterati/react"
import { X } from "lucide-react"
import { type ReactNode, useEffect, useId, useLayoutEffect, useRef, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  Access,
  type Contact,
  type ContactRules,
  type ListContactsResponse,
} from "@rpc/letterati/v1/contacts_pb"
import type { ListGroupsResponse } from "@rpc/letterati/v1/groups_pb"

import { Composer } from "@/composer"
import { Ask, Choose, Entry, Folded, Limit } from "@/contact-parts"
import { Conversation, Trouble } from "@/conversation"
import { Doing, Waits } from "@/doing"
import { Groups } from "@/groups"
import { standingOf } from "@/lib/agents"
import {
  accountOf,
  refusedText,
  useAccess,
  useContact,
  useContacts,
  useRules,
} from "@/lib/contacts"
import { standingIn, useGroups } from "@/lib/groups"
import { platformName, usePlatforms } from "@/lib/im"
import { opens } from "@/lib/presence"
import { say } from "@/lib/talk"
import { Missing } from "@/missing"
import { Why } from "@/models"
import { Note } from "@/note"
import { Card, Onward, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { Return, since } from "@/pausing"
import { doingOf } from "@/room"
import { Button } from "@/ui/button"
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
  DialogTrigger,
} from "@/ui/dialog"

/** What is open of what the page keeps behind one line. */
interface Shown {
  refused?: boolean
  groups?: boolean
}

/** Where the lists of an agent's contacts and groups were left for one of them, to come
 * back to the same place. */
let left: { agentId: string; top: number; shown: Shown } | undefined

/** The way to an agent's contacts and groups. Without an account on a messaging platform
 * nobody else can write to it. */
export function ContactsPart({ agent: { id: agentId } }: { agent: Agent }) {
  const on = usePlatforms(agentId).data?.platforms.some((p) => p.account)
  const { data } = useContacts(agentId, on)
  const groups = useGroups(agentId, on)
  // From here one comes to the beginning of the list.
  useEffect(() => {
    left = undefined
  }, [])
  if (!on || !data || groups.isPending) return null
  const { allowed, refused, contacts } = data
  const all = groups.data?.groups ?? []
  const isIn = all.filter(({ agents }) =>
    agents.some((a) => a.agentId === agentId && !["blocked", "left"].includes(standingIn(a))),
  )
  const unread = [...contacts, ...all].reduce((sum, one) => sum + one.unread, 0)
  const there = [
    ...(allowed > 0 ? [m.contacts_allowed({ count: allowed })] : []),
    ...(isIn.length > 0 ? [m.groups_count({ count: isIn.length })] : []),
  ]
  const counts = [
    ...(unread > 0 ? [m.nav_unread({ count: unread })] : []),
    ...(refused > 0 ? [m.contacts_refused({ count: refused })] : []),
  ]
  return (
    <Part title={m.contacts_title()}>
      <Card>
        <Onward to="/agents/$agentId/contacts" label={there.join(" · ") || m.agent_none()}>
          {counts.join(" · ")}
        </Onward>
      </Card>
    </Part>
  )
}

/** The people who write to an agent, and who of them may, and the groups it is in. */
export function Contacts({ agent }: { agent: Agent }) {
  const { id: agentId } = agent
  const { data, error, refetch } = useContacts(agentId)
  const groups = useGroups(agentId)
  const set = useRules(agentId)
  if (!data) return error && <ReadFailed again={refetch} />
  // They come at once, or what one has just come to would move.
  if (groups.isPending) return null
  const { open, wakes } = data.rules!
  return (
    <>
      <Part title={m.contacts_rules()}>
        <Card>
          <Everybody agent={agent} rules={data.rules!} />
          <Limit
            label={m.contacts_limit()}
            wakes={wakes}
            keep={(to) => set.mutateAsync({ open, wakes: to })}
          />
        </Card>
      </Part>
      <Lists agent={agent} contacts={data} groups={groups.data} again={groups.refetch} />
    </>
  )
}

/** Whether those may talk with it on whom nothing is decided. That lets strangers in,
 * so it is asked once more; the other way it is not. */
function Everybody({
  agent: { id: agentId, name },
  rules: { open, wakes },
}: {
  agent: Agent
  rules: ContactRules
}) {
  const label = useId()
  const [asked, setAsked] = useState(false)
  const set = useRules(agentId)
  const change = (to: boolean) =>
    set.mutate({ open: to, wakes }, { onSuccess: () => setAsked(false) })
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3 border-t px-4.5 py-3 first:border-t-0">
      <div className="ui flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <span id={label}>{m.contacts_default()}</span>
        <Choose
          label={label}
          value={asked || open ? "open" : "shut"}
          choices={[
            ["shut", m.contacts_refuse()],
            ["open", m.contacts_allow()],
          ]}
          disabled={set.isPending}
          choose={(to) => {
            if (to === "open") setAsked(!open)
            else if (asked) setAsked(false)
            else change(false)
          }}
        />
      </div>
      {asked && !open ? (
        <Ask
          yes={m.contacts_open_yes()}
          busy={set.isPending}
          go={() => change(true)}
          close={() => setAsked(false)}
        >
          {m.contacts_open_ask({ name })}
        </Ask>
      ) : (
        <output className="remark text-pretty text-muted-foreground">
          {open ? m.contacts_open({ name }) : m.contacts_shut({ name })}
        </output>
      )}
      {set.error && <Why reason={{ text: m.models_failed() }} />}
    </div>
  )
}

/** What scrolls is the page around it. */
const around = (box: Element | null) => box?.closest(".overflow-y-auto")

function Lists({
  agent,
  contacts,
  groups,
  again,
}: {
  agent: Agent
  contacts: ListContactsResponse
  groups?: ListGroupsResponse
  /** Reads the groups once more. */
  again(): unknown
}) {
  const { id: agentId } = agent
  const [was] = useState(() => (left?.agentId === agentId ? left : undefined))
  const [shown, setShown] = useState<Shown>(was?.shown ?? {})
  const box = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (was) around(box.current)?.scrollTo({ top: was.top })
  }, [was])
  const leave = () => {
    left = { agentId, top: around(box.current)?.scrollTop ?? 0, shown }
  }
  return (
    <div ref={box} className="grid grid-cols-[minmax(0,1fr)] gap-8">
      <People
        all={contacts}
        shown={!!shown.refused}
        show={(refused) => setShown({ ...shown, refused })}
        leave={leave}
      />
      {!groups ? (
        <ReadFailed text={m.groups_failed()} again={again} />
      ) : (
        groups.groups.length > 0 && (
          <Groups
            agent={agent}
            all={groups}
            shown={!!shown.groups}
            show={(to) => setShown({ ...shown, groups: to })}
            leave={leave}
          />
        )
      )}
    </div>
  )
}

function People({
  all: { contacts, allowed, refused },
  shown,
  show,
  leave,
}: {
  all: ListContactsResponse
  /** Whether those are to be seen who may not. */
  shown: boolean
  show(shown: boolean): void
  leave(): void
}) {
  const rows = (open: boolean) =>
    contacts.filter((c) => c.open === open).map((c) => <Row key={c.id} contact={c} leave={leave} />)
  return (
    <Part title={m.contacts_title()}>
      {allowed + refused === 0 ? (
        <p className="ui text-muted-foreground">{m.contacts_none()}</p>
      ) : (
        <Card>
          {rows(true)}
          {refused > 0 && (
            <Folded label={m.contacts_refused({ count: refused })} shown={shown} show={show}>
              {rows(false)}
            </Folded>
          )}
        </Card>
      )}
    </Part>
  )
}

/** Who it is, where they write, and of those who may not why they may not. */
const Row = ({ contact, leave }: { contact: Contact; leave(): void }) => (
  <Entry
    to="/agents/$agentId/contacts/$contactId"
    params={{ agentId: contact.agentId, contactId: contact.id }}
    onClick={leave}
    sign={<Seal name={contact.name} size={24} />}
    name={contact.name}
    about={[platformName(contact.platform), !contact.open && refusedText(contact)]
      .filter(Boolean)
      .join(" · ")}
    unread={contact.unread}
    at={contact.lastMessageAt}
  />
)

/** The private chat of an agent with somebody. */
export function ContactPage({ agent, id }: { agent: Agent; id: string }) {
  const { contact, failed, again } = useContact(id)
  if (failed) return <ReadFailed className="p-6" again={again} />
  if (contact === undefined) return null
  if (!contact || contact.agentId !== agent.id) return <Missing />
  return <ContactTalk agent={agent} contact={contact} />
}

function ContactTalk({ agent, contact }: { agent: Agent; contact: Contact }) {
  const { id, name, personId, open } = contact
  const { workingSince, problem } = contact.agent!
  const external = { id: personId, name, external: true }
  const next = contact.nextAt && timestampMs(contact.nextAt)
  const [asked, setAsked] = useState<Access>()
  // The agent there is told whether the user looks on.
  useEffect(() => {
    opens(id)
    return () => opens(undefined)
  }, [id])

  // As in a room, what goes on and the way to stop it are at the box one writes in.
  let line: ReactNode = null
  if (workingSince)
    line = (
      <Doing room={id} since={workingSince}>
        {doingOf(agent, contact.agent!)}
      </Doing>
    )
  else if (next && !problem) line = <Waits key={next} room={id} at={next} />
  const who = (of: string) => (of === personId ? external : agent)
  const writes = open && !agent.dormantSince && standingOf(agent) !== "leaving"
  return (
    <Conversation
      id={id}
      draft={writes ? `rooms/${id}` : undefined}
      name={name}
      unread={contact.unread}
      who={who}
      present={[agent]}
      since={workingSince}
      room
      told
      between={{ agent, external }}
      back={{ to: "/agents/$agentId/contacts", params: { agentId: agent.id } }}
      head={
        <>
          <About agent={agent} contact={contact} asked={asked} ask={setAsked} />
          <span className="label min-w-0 flex-1 truncate text-muted-foreground">
            {platformName(contact.platform)}
          </span>
        </>
      }
      trouble={open && problem && !workingSince && <Trouble of={[{ id: agent.id, problem }]} />}
    >
      {agent.dormantSince ? (
        <Note text={since(agent)}>
          <Return agent={agent} />
        </Note>
      ) : open ? (
        standingOf(agent) === "leaving" ? null : (
          <Composer
            draft={`rooms/${id}`}
            near={[id]}
            called={who}
            name={agent.name}
            hue={agent.hue}
            working={!!workingSince}
            placeholder={m.contact_whisper({ name: agent.name })}
            above={line}
            send={(...what) => say(id, ...what)}
          />
        )
      ) : (
        <>
          {line && <div className="mb-3">{line}</div>}
          <Note text={standing(contact, agent)}>
            <Button
              variant="outline"
              className="max-md:h-11"
              onClick={() => setAsked(Access.ALLOWED)}
            >
              {m.contacts_allow()}
            </Button>
          </Note>
        </>
      )}
    </Conversation>
  )
}

/** What holds now, in full. */
function standing({ name, open, access }: Contact, { name: agent }: Agent) {
  if (open) return m.contact_is_open({ name, agent })
  return access === Access.BLOCKED
    ? m.contact_is_blocked({ name, agent })
    : m.contact_is_shut({ name, agent })
}

/** The portrait and the name of somebody, which open who it is and whether they may
 * talk with the agent. Letting them in is asked once more, by their account; the other
 * way it is not. */
function About({
  agent,
  contact,
  asked,
  ask,
}: {
  agent: Agent
  contact: Contact
  /** What was chosen that lets them in, to be asked about. */
  asked?: Access
  ask(access?: Access): void
}) {
  const label = useId()
  const [shown, setShown] = useState(false)
  const set = useAccess(contact.id)
  const { name, handle, access, open } = contact
  const byDefault = useContacts(contact.agentId).data?.rules?.open
  const change = (to: Access) => set.mutate(to, { onSuccess: () => ask(undefined) })
  const names = {
    [Access.UNSPECIFIED]: m.contact_default(),
    [Access.ALLOWED]: m.contacts_allow(),
    [Access.BLOCKED]: m.contact_block(),
  }
  return (
    <Dialog
      open={shown || asked !== undefined}
      onOpenChange={(to) => {
        setShown(to)
        if (!to) ask(undefined)
      }}
    >
      <h1 className="-ml-2 min-w-0">
        <DialogTrigger
          render={
            <Button
              variant="ghost"
              aria-label={m.contact_about({ name })}
              className="h-10 max-w-full justify-start gap-2.5 px-2 max-md:h-11"
            />
          }
        >
          <Seal name={name} size={30} />
          <span className="ui-strong truncate">{name}</span>
        </DialogTrigger>
      </h1>
      <DialogContent
        showCloseButton={false}
        className="max-h-[calc(100dvh-2rem)] grid-cols-[minmax(0,1fr)] gap-4 overflow-y-auto sm:max-w-md"
      >
        <DialogTitle className="ui-strong pr-10 wrap-anywhere">{name}</DialogTitle>
        <DialogDescription className="ui -mt-3 wrap-anywhere text-muted-foreground">
          {[handle && `@${handle}`, platformName(contact.platform)].filter(Boolean).join(" · ")}
        </DialogDescription>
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
        <p id={label} className="ui">
          {m.contact_access()}
        </p>
        <Choose
          label={label}
          value={String(asked ?? access)}
          choices={[Access.UNSPECIFIED, Access.ALLOWED, Access.BLOCKED].map(
            (one): [string, string] => [String(one), names[one]],
          )}
          disabled={set.isPending}
          choose={(value) => {
            const to = Number(value) as Access
            const lets = to === Access.ALLOWED || (to === Access.UNSPECIFIED && byDefault)
            if (to === access) ask(undefined)
            else if (lets && !open) ask(to)
            else change(to)
            setShown(true)
          }}
        />
        {asked === undefined ? (
          <output className="ui text-pretty wrap-anywhere">{standing(contact, agent)}</output>
        ) : (
          <Ask
            yes={m.contacts_allow()}
            busy={set.isPending}
            go={() => {
              setShown(true)
              change(asked)
            }}
            close={() => ask(undefined)}
          >
            {m.contact_allow_ask({ account: accountOf(contact), agent: agent.name })}
          </Ask>
        )}
        {set.error && <Why reason={{ text: m.models_failed() }} />}
      </DialogContent>
    </Dialog>
  )
}
