import { Link, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { type ReactNode, type SubmitEvent, useEffect, useId, useRef, useState } from "react"

import { Forwards } from "@/agent-forwards"
import { Programs } from "@/agent-programs"
import { isHere } from "@/lib/agents"
import {
  api,
  grantText,
  isAsleep,
  refusal,
  standing,
  useAct,
  useSpaces,
  useSteady,
} from "@/lib/spaces"
import { Actions, Why } from "@/models"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  GrantMode,
  type Space,
  SpaceError_Kind as Refusal,
  type SpaceGrant,
  SpaceState,
} from "@rpc/letterati/v1/spaces_pb"
import { Connectors } from "@/space-connectors"
import { Word } from "@/space-state"
import { TerminalLink } from "@/space-terminal"
import { Button, buttonVariants } from "@/ui/button"
import { Field, FieldError, FieldLabel } from "@/ui/field"
import { Textarea } from "@/ui/textarea"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

const { EXCLUSIVE, AUTHORIZED } = GrantMode

/** The Spaces an agent has. What cannot be given to it is not offered. */
export function SpacesPart({
  agent,
  give,
}: {
  agent: Agent
  /** One to give it now. An address says so, and may say anything. */
  give?: string
}) {
  const { data, error, refetch } = useSpaces()
  const has = data?.spaces.flatMap((space) => {
    const grant = space.grants.find((g) => g.agentId === agent.id)
    return grant ? [{ space, grant }] : []
  })
  return (
    <Part title={m.spaces_title()}>
      {error && !data && <ReadFailed again={refetch} />}
      {!!has?.length && (
        <Card>
          {has.map(({ space, grant }) => (
            <Held key={space.id} space={space} grant={grant} agent={agent} />
          ))}
        </Card>
      )}
      {/* While it is paused or away, the core gives it no other. */}
      {data && isHere(agent) && <Another agent={agent} all={data.spaces} give={give} />}
      {has?.length === 0 && !isHere(agent) && (
        <p className="ui text-muted-foreground">{m.agent_none()}</p>
      )}
    </Part>
  )
}

/** The way to give it one that it does not have, or to where there will be one. */
function Another({ agent, all, give }: { agent: Agent; all: Space[]; give?: string }) {
  const navigate = useNavigate()
  const [giving, setGiving] = useState(false)
  const spaces = all.filter(({ grants }) =>
    grants.every((g) => g.agentId !== agent.id && g.mode !== EXCLUSIVE),
  )
  const wanted = spaces.find((s) => s.id === give)?.id
  function close() {
    setGiving(false)
    // Loaded again, the page would open the form once more.
    if (give) void navigate({ to: ".", search: {}, replace: true })
  }
  if (spaces.length > 0 && (giving || wanted))
    return (
      <Card>
        <div className="px-4.5 py-3.5">
          <GrantForm agent={agent} spaces={spaces} wanted={wanted} close={close} />
        </div>
      </Card>
    )
  return (
    <Actions>
      {spaces.length > 0 ? (
        <Button variant="outline" className="max-md:h-11" onClick={() => setGiving(true)}>
          {m.space_give()}
        </Button>
      ) : (
        <Link
          to="/admin/spaces"
          className={cn(buttonVariants({ variant: "outline" }), "max-md:h-11")}
        >
          {m.space_add()}
        </Link>
      )}
    </Actions>
  )
}

function Held({ space, grant, agent }: { space: Space; grant: SpaceGrant; agent: Agent }) {
  const [open, setOpen] = useState<"change" | "take">()
  const main = useAct(() => api.setMainSpace({ spaceId: space.id, agentId: agent.id }))
  const { mode, note } = grant
  const { name } = space.place!
  const now = useSteady(space)
  const close = () => setOpen(undefined)
  return (
    <fieldset
      aria-label={name}
      className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3 border-t px-4.5 py-3 first:border-t-0"
    >
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div className="min-w-0">
          <div className="ui truncate">{name}</div>
          <div className="flex flex-wrap items-center gap-x-3">
            <span className="caption text-muted-foreground">{grantText(grant)}</span>
            {now.state !== SpaceState.CONNECTED && (
              <Link
                to="/admin/spaces/$spaceId"
                params={{ spaceId: space.id }}
                className="inline-flex items-center gap-1 outline-none focus-visible:ring-2 focus-visible:ring-ring max-md:-my-2.5 max-md:h-11"
              >
                <Word of={standing(now)} />
                <span className="sr-only">{m.coding_open_space()}</span>
                <ChevronRight className="size-3.5 text-muted-foreground" />
              </Link>
            )}
          </div>
        </div>
        {!open && (
          <Actions>
            <TerminalLink space={space} />
            {mode === EXCLUSIVE && !grant.main && (
              <Button
                variant="ghost"
                className="max-md:h-11"
                disabled={main.isPending}
                onClick={() => main.mutate()}
              >
                {m.space_main_set()}
              </Button>
            )}
            <Button variant="ghost" className="max-md:h-11" onClick={() => setOpen("change")}>
              {m.space_change()}
            </Button>
            <Button variant="outline" className="max-md:h-11" onClick={() => setOpen("take")}>
              {m.space_take()}
            </Button>
          </Actions>
        )}
      </div>
      {main.error && <Why reason={refusal(main.error)} />}
      {note && open !== "change" && (
        <p className="ui wrap-anywhere whitespace-pre-wrap text-muted-foreground">{note}</p>
      )}
      {!open && space.state === SpaceState.CONNECTED && <Programs space={space} />}
      {!open && (
        <div className="-mx-4.5 border-t last:-mb-3">
          <Connectors space={space} />
        </div>
      )}
      {!open && <Forwards spaceId={space.id} agent={agent} />}
      {open === "change" && (
        <GrantForm agent={agent} spaces={[space]} grant={grant} close={close} />
      )}
      {open === "take" && <TakeBack space={space} grant={grant} agent={agent} close={close} />}
    </fieldset>
  )
}

function TakeBack({
  space,
  grant,
  agent: { id: agentId, name },
  close,
}: {
  space: Space
  grant: SpaceGrant
  agent: Agent
  close(): void
}) {
  const take = useAct(() => api.revokeSpace({ spaceId: space.id, agentId }))
  const connected = space.state === SpaceState.CONNECTED
  return (
    <>
      <p className="ui text-pretty">
        {(connected
          ? m.space_take_text
          : isAsleep(space)
            ? m.space_take_stopped
            : m.space_take_away)({ name })}
      </p>
      {grant.main && <p className="ui text-pretty">{m.space_main_gone({ name })}</p>}
      {grant.mode === EXCLUSIVE && space.openTerminals > 0 && (
        <p className="ui text-pretty">{m.space_terminals_end()}</p>
      )}
      {take.error && <Why reason={refusal(take.error)} />}
      <Actions>
        <Button
          variant="destructive"
          className="max-w-full max-md:h-11"
          disabled={take.isPending}
          onClick={() => take.mutate()}
        >
          <span className="truncate">
            {take.isPending && connected ? m.space_taking() : m.space_take_yes({ name })}
          </span>
        </Button>
        <Button variant="ghost" className="max-md:h-11" disabled={take.isPending} onClick={close}>
          {m.space_keep()}
        </Button>
      </Actions>
    </>
  )
}

/** Gives an agent one of the Spaces, or changes how it has one. */
function GrantForm({
  agent: { id: agentId, name },
  spaces,
  grant,
  wanted,
  close,
}: {
  agent: Agent
  spaces: Space[]
  /** How it has the only one of the Spaces already. */
  grant?: SpaceGrant
  /** The one that is chosen from the start. */
  wanted?: string
  close(): void
}) {
  const id = useId()
  const form = useRef<HTMLFormElement>(null)
  const [picked, pick] = useState(wanted)
  const [chosen, choose] = useState(grant?.mode)
  const [note, setNote] = useState(grant?.note ?? "")
  // One that was picked and is gone is not taken for the one that is left.
  const space = spaces.find((s) => s.id === (picked ?? (spaces.length === 1 && s.id)))
  // Somebody may have got it on another page meanwhile.
  const shared = !!space?.grants.some((g) => g !== grant)
  const mode = shared ? AUTHORIZED : (chosen ?? EXCLUSIVE)
  const act = useAct((spaceId: string) => {
    const to = { spaceId, agentId, mode, note }
    return grant ? api.changeGrant(to) : api.grantSpace(to)
  })
  const why = act.error ? refusal(act.error) : undefined
  const long = why?.kind === Refusal.NOTE
  const machine = space?.machine

  // Who comes here to give it finds the form, wherever on the page it is.
  useEffect(() => {
    if (wanted) form.current?.scrollIntoView({ block: "nearest" })
  }, [wanted])

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (space) act.mutate(space.id, { onSuccess: close })
  }

  return (
    <form ref={form} onSubmit={submit} className="grid scroll-my-6 grid-cols-[minmax(0,1fr)] gap-4">
      {!grant && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
          <FieldLabel id={`${id}-space`}>{m.space_which()}</FieldLabel>
          <ToggleGroup
            aria-labelledby={`${id}-space`}
            variant="outline"
            className="w-full flex-wrap"
            value={space ? [space.id] : []}
            // Pressing the chosen one again would leave none.
            onValueChange={([next]) => {
              if (!next) return
              pick(next)
              act.reset()
            }}
          >
            {spaces.map(({ id: value, place }) => (
              <ToggleGroupItem key={value} value={value} className="max-w-full max-md:h-11">
                <span className="truncate">{place!.name}</span>
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
        </div>
      )}
      <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
        <FieldLabel id={`${id}-way`}>{m.space_way()}</FieldLabel>
        {shared ? (
          <p className="ui text-pretty text-muted-foreground">{m.space_only_authorized()}</p>
        ) : (
          <ToggleGroup
            aria-labelledby={`${id}-way`}
            variant="outline"
            orientation="vertical"
            className="w-full"
            value={[String(mode)]}
            onValueChange={([next]) => next && choose(Number(next))}
          >
            <Way value={EXCLUSIVE} name={m.space_exclusive()}>
              {m.space_exclusive_text()}
            </Way>
            <Way value={AUTHORIZED} name={m.space_authorized()}>
              {m.space_authorized_text()}
            </Way>
          </ToggleGroup>
        )}
      </div>
      <Field data-invalid={long || undefined}>
        <FieldLabel htmlFor={`${id}-note`}>{m.space_note()}</FieldLabel>
        <Textarea
          id={`${id}-note`}
          value={note}
          onChange={(e) => {
            setNote(e.target.value)
            if (act.error) act.reset()
          }}
          aria-invalid={long || undefined}
        />
        {long && <FieldError>{why!.text}</FieldError>}
      </Field>
      {mode === AUTHORIZED && <Remark>{m.space_shared()}</Remark>}
      {mode === EXCLUSIVE && machine && !machine.administrator && (
        <Remark>{m.space_no_admin({ user: machine.user })}</Remark>
      )}
      {mode === AUTHORIZED && grant?.main && <Remark>{m.space_main_gone({ name })}</Remark>}
      {!!space?.openTerminals && (mode === EXCLUSIVE) !== (grant?.mode === EXCLUSIVE) && (
        <Remark>{m.space_terminals_end()}</Remark>
      )}
      {why && !long && <Why reason={why} />}
      <Actions>
        <Button type="submit" className="max-w-full max-md:h-11" disabled={!space || act.isPending}>
          <span className="truncate">{grant ? m.space_save() : m.space_give_to({ name })}</span>
        </Button>
        <Button variant="ghost" className="max-md:h-11" onClick={close}>
          {grant ? m.space_leave() : m.space_give_not()}
        </Button>
      </Actions>
    </form>
  )
}

const Way = ({
  value,
  name,
  children,
}: {
  value: GrantMode
  name: string
  children: ReactNode
}) => (
  <ToggleGroupItem
    value={String(value)}
    className="h-auto flex-col items-start gap-0.5 px-3 py-2 text-left whitespace-normal"
  >
    <span>{name}</span>
    <span className="label text-pretty text-muted-foreground">{children}</span>
  </ToggleGroupItem>
)

const Remark = ({ children }: { children: ReactNode }) => (
  <p className="ui text-pretty text-caution">{children}</p>
)
