import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight, X } from "lucide-react"
import { type ReactNode, useEffect, useId, useLayoutEffect, useRef, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  Access,
  type Contact,
  type ContactRules,
  type ListContactsResponse,
} from "@rpc/letterati/v1/contacts_pb"

import { Composer } from "@/composer"
import { Conversation, Replaced, Trouble } from "@/conversation"
import { Doing } from "@/doing"
import { standingOf } from "@/lib/agents"
import {
  accountOf,
  refusedText,
  useAccess,
  useContact,
  useContacts,
  useRules,
} from "@/lib/contacts"
import { platformName, usePlatforms } from "@/lib/im"
import { opens } from "@/lib/presence"
import { say } from "@/lib/talk"
import { when } from "@/lib/when"
import { Missing } from "@/missing"
import { Actions, Why } from "@/models"
import { Note } from "@/note"
import { Card, lineOf, Onward, Part, pressable } from "@/page"
import { m } from "@/paraglide/messages"
import { Return, since } from "@/pausing"
import { doingOf } from "@/room"
import { Unread } from "@/side"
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
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** Where the list of an agent's contacts was left for one of them, to come back to
 * the same place. */
let left: { agentId: string; top: number; refused: boolean } | undefined

/** The way to an agent's contacts. Without an account on a messaging platform nobody
 * else can write to it. */
export function ContactsPart({ agent: { id: agentId } }: { agent: Agent }) {
  const on = usePlatforms(agentId).data?.platforms.some((p) => p.account)
  const { data } = useContacts(agentId, on)
  // From here one comes to the beginning of the list.
  useEffect(() => {
    left = undefined
  }, [])
  if (!on || !data) return null
  const { allowed, refused, contacts } = data
  const unread = contacts.reduce((sum, c) => sum + c.unread, 0)
  const counts = [
    ...(unread > 0 ? [m.nav_unread({ count: unread })] : []),
    ...(refused > 0 ? [m.contacts_refused({ count: refused })] : []),
  ]
  return (
    <Part title={m.contacts_title()}>
      <Card>
        <Onward
          to="/agents/$agentId/contacts"
          label={allowed > 0 ? m.contacts_allowed({ count: allowed }) : m.agent_none()}
        >
          {counts.join(" · ")}
        </Onward>
      </Card>
    </Part>
  )
}

/** The people who write to an agent, and who of them may. */
export function Contacts({ agent }: { agent: Agent }) {
  const { data, error } = useContacts(agent.id)
  if (!data) return error && <p className="ui text-stuck">{m.read_failed()}</p>
  return (
    <>
      <Part title={m.contacts_rules()}>
        <Card>
          <Everybody agent={agent} rules={data.rules!} />
          <Limit agentId={agent.id} rules={data.rules!} />
        </Card>
      </Part>
      <People agentId={agent.id} all={data} />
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
        <output className="caption text-pretty text-muted-foreground">
          {open ? m.contacts_open({ name }) : m.contacts_shut({ name })}
        </output>
      )}
      {set.error && <Why reason={{ text: m.models_failed() }} />}
    </div>
  )
}

/** One of a few, of which one always is. */
const Choose = <T extends string>({
  label,
  value,
  choices,
  disabled,
  choose,
}: {
  /** The id of what it is called by. */
  label: string
  value: T
  choices: [T, string][]
  disabled: boolean
  choose(value: T): void
}) => (
  <ToggleGroup
    aria-labelledby={label}
    variant="outline"
    disabled={disabled}
    value={[value]}
    // Pressing the chosen one again would leave none.
    onValueChange={([next]) => next && next !== value && choose(next as T)}
  >
    {choices.map(([one, text]) => (
      <ToggleGroupItem key={one} value={one} className="max-md:h-11">
        {text}
      </ToggleGroupItem>
    ))}
  </ToggleGroup>
)

const Ask = ({
  yes,
  busy,
  go,
  close,
  children,
}: {
  yes: string
  busy: boolean
  go(): void
  close(): void
  children: string
}) => (
  <div className="grid gap-3">
    <p role="alert" className="ui text-pretty wrap-anywhere">
      {children}
    </p>
    <Actions>
      <Button className="max-md:h-11" disabled={busy} onClick={go}>
        {yes}
      </Button>
      <Button variant="ghost" className="max-md:h-11" disabled={busy} onClick={close}>
        {m.im_leave()}
      </Button>
    </Actions>
  </div>
)

/** As the core counts it. */
const mostWakes = 500

/** How often each of them can wake it. It is kept as soon as one is done with the
 * field. */
function Limit({ agentId, rules: { open, wakes } }: { agentId: string; rules: ContactRules }) {
  const id = useId()
  // What is typed and not kept yet.
  const [typed, setTyped] = useState<string>()
  const [wrong, setWrong] = useState(false)
  const set = useRules(agentId)

  function done() {
    if (typed === undefined || set.isPending) return
    const to = Number(typed)
    if (to === wakes) return setTyped(undefined)
    if (to < 1 || to > mostWakes) return setWrong(true)
    set.mutate({ open, wakes: to }, { onSuccess: () => setTyped(undefined) })
  }

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        done()
      }}
      className="grid gap-1 border-t px-4.5 py-2.5"
    >
      <div className="ui flex min-h-8 items-center justify-between gap-4">
        <label htmlFor={id}>{m.contacts_limit()}</label>
        <Input
          id={id}
          inputMode="numeric"
          autoComplete="off"
          value={typed ?? String(wakes)}
          onChange={(e) => {
            setTyped(e.target.value.replace(/\D/g, "").slice(0, 4))
            setWrong(false)
            set.reset()
          }}
          onBlur={done}
          aria-invalid={wrong || undefined}
          aria-describedby={wrong ? `${id}-wrong` : undefined}
          className="w-20 shrink-0 text-right tabular-nums max-md:h-11"
        />
      </div>
      {wrong && (
        <p id={`${id}-wrong`} role="alert" className="caption text-stuck">
          {m.contacts_limit_wrong()}
        </p>
      )}
      {set.error && <Why reason={{ text: m.models_failed() }} />}
    </form>
  )
}

/** What scrolls is the page around it. */
const around = (box: Element | null) => box?.closest(".overflow-y-auto")

function People({
  agentId,
  all: { contacts, allowed, refused },
}: {
  agentId: string
  all: ListContactsResponse
}) {
  const [was] = useState(() => (left?.agentId === agentId ? left : undefined))
  const [shown, setShown] = useState(was?.refused ?? false)
  const box = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (was) around(box.current)?.scrollTo({ top: was.top })
  }, [was])
  const leave = () => {
    left = { agentId, top: around(box.current)?.scrollTop ?? 0, refused: shown }
  }
  const rows = (open: boolean) =>
    contacts.filter((c) => c.open === open).map((c) => <Row key={c.id} contact={c} leave={leave} />)
  return (
    <Part title={m.contacts_title()}>
      {allowed + refused === 0 ? (
        <p className="ui text-muted-foreground">{m.contacts_none()}</p>
      ) : (
        <div ref={box}>
          <Card>
            {rows(true)}
            {refused > 0 && (
              <div className="border-t first:border-t-0">
                <button
                  type="button"
                  aria-expanded={shown}
                  onClick={() => setShown(!shown)}
                  className={cn(lineOf, pressable, "w-full justify-start gap-2 border-t-0")}
                >
                  <ChevronRight
                    className={cn("size-4 text-muted-foreground", shown && "rotate-90")}
                  />
                  {m.contacts_refused({ count: refused })}
                </button>
                {shown && <div className="border-t">{rows(false)}</div>}
              </div>
            )}
          </Card>
        </div>
      )}
    </Part>
  )
}

/** Who it is, where they write, and of those who may not why they may not. */
const Row = ({ contact, leave }: { contact: Contact; leave(): void }) => (
  <Link
    to="/agents/$agentId/contacts/$contactId"
    params={{ agentId: contact.agentId, contactId: contact.id }}
    onClick={leave}
    className={cn(lineOf, pressable, "flex-nowrap gap-x-2.5")}
  >
    <Seal name={contact.name} size={24} />
    <span className="grid min-w-0 flex-1 gap-0.5">
      <span className="truncate">{contact.name}</span>
      <span className="caption truncate text-muted-foreground">
        {platformName(contact.platform)}
        {!contact.open && ` · ${refusedText(contact)}`}
      </span>
    </span>
    <Unread count={contact.unread} />
    <span className="label shrink-0 text-muted-foreground tabular-nums">
      {contact.lastMessageAt && when(timestampMs(contact.lastMessageAt))}
    </span>
    <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
  </Link>
)

/** The private chat of an agent with somebody. */
export function ContactPage({ agent, id }: { agent: Agent; id: string }) {
  const { contact, failed } = useContact(id)
  if (failed) return <p className="ui p-6 text-stuck">{m.read_failed()}</p>
  if (contact === undefined) return null
  if (!contact || contact.agentId !== agent.id) return <Missing />
  return <ContactTalk agent={agent} contact={contact} />
}

/** Beyond this it is the limit that keeps the agent from looking, and nothing that is
 * over in a moment. */
const soon = 60_000

function ContactTalk({ agent, contact }: { agent: Agent; contact: Contact }) {
  const { id, name, personId, stopped, open } = contact
  const { workingSince, problem, standIn } = contact.agent!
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
  return (
    <Conversation
      id={id}
      name={name}
      unread={contact.unread}
      who={(of) => (of === personId ? external : agent)}
      present={agent}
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
      status={stopped && open && m.contact_is_stopped({ name })}
      trouble={
        open &&
        (problem ? (
          !workingSince && <Trouble of={[{ id: agent.id, problem }]} />
        ) : (
          <Replaced of={standIn && !agent.dormantSince ? [{ id: agent.id, standIn }] : []} />
        ))
      }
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
            name={agent.name}
            hue={agent.hue}
            working={!!workingSince}
            placeholder={m.contact_whisper({ name: agent.name })}
            above={line}
            send={(text, to, files) => say(id, text, to, files)}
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

/** When it turns to what was said, if the external person has used up how often they may wake
 * it. */
function Waits({ room, at }: { room: string; at: number }) {
  const [now] = useState(Date.now)
  return (
    at - now > soon && (
      <Doing room={room}>
        {/* The time is what matters in it, and it stands at the end. */}
        <span className="block whitespace-normal">{m.contact_waits({ time: when(at) })}</span>
      </Doing>
    )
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
