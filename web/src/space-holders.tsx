import { Seal } from "@letterati/react"
import { type ReactNode, type SubmitEvent, useId, useState } from "react"

import { api, refusal, useAct } from "@/lib/spaces"
import { Actions, Why } from "@/models"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  GrantMode,
  type Space,
  SpaceError_Kind as Refusal,
  type SpaceGrant,
  SpaceState,
} from "@rpc/letterati/v1/spaces_pb"
import { Button } from "@/ui/button"
import { Field, FieldError, FieldLabel } from "@/ui/field"
import { Textarea } from "@/ui/textarea"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

const { EXCLUSIVE, AUTHORIZED } = GrantMode

/** Whom a Space is given to. What cannot be is not offered. */
export function HoldersPart({ space, agents }: { space: Space; agents: Agent[] }) {
  const [giving, setGiving] = useState(false)
  const { grants } = space
  const holders = grants.flatMap((grant) => {
    const agent = agents.find((a) => a.id === grant.agentId)
    return agent ? [{ grant, agent }] : []
  })
  const others = agents.filter((a) => !a.dormantSince && grants.every((g) => g.agentId !== a.id))
  const alone = holders.find(({ grant }) => grant.mode === EXCLUSIVE)
  const close = () => setGiving(false)
  return (
    <Part title={m.space_holders()}>
      {holders.length > 0 && (
        <Card>
          {holders.map(({ grant, agent }) => (
            <Holder key={agent.id} space={space} grant={grant} agent={agent} />
          ))}
        </Card>
      )}
      {alone ? (
        others.length > 0 && (
          <p className="ui text-pretty text-muted-foreground">
            {m.space_one_alone({ name: alone.agent.name })}
          </p>
        )
      ) : giving && others.length > 0 ? (
        <Card>
          <div className="px-4.5 py-3.5">
            <GrantForm space={space} agents={others} close={close} />
          </div>
        </Card>
      ) : (
        <>
          {holders.length === 0 && (
            <p className="ui text-pretty text-muted-foreground">
              {agents.length > 0 ? m.space_nobody() : m.admin_nobody()}
            </p>
          )}
          {others.length > 0 && (
            <Actions>
              <Button variant="outline" className="max-md:h-11" onClick={() => setGiving(true)}>
                {m.space_give()}
              </Button>
            </Actions>
          )}
        </>
      )}
    </Part>
  )
}

function Holder({ space, grant, agent }: { space: Space; grant: SpaceGrant; agent: Agent }) {
  const [open, setOpen] = useState<"change" | "take">()
  const main = useAct(() => api.setMainSpace({ spaceId: space.id, agentId: agent.id }))
  const { mode, note } = grant
  const close = () => setOpen(undefined)
  return (
    <fieldset
      aria-label={agent.name}
      className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3 border-t px-4.5 py-3 first:border-t-0"
    >
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div className="flex min-w-0 items-center gap-2.5">
          <Seal name={agent.name} hue={agent.hue} size={24} />
          <div className="min-w-0">
            <div className="ui truncate">{agent.name}</div>
            <div className="caption text-muted-foreground">
              {mode === EXCLUSIVE ? m.space_exclusive() : m.space_authorized()}
              {grant.main && ` · ${m.space_main()}`}
            </div>
          </div>
        </div>
        {!open && (
          <Actions>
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
      {open === "change" && (
        <GrantForm space={space} agents={[agent]} grant={grant} close={close} />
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
        {connected ? m.space_take_text({ name }) : m.space_take_away({ name })}
      </p>
      {grant.main && <p className="ui text-pretty">{m.space_main_gone({ name })}</p>}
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

/** Gives a Space to one of the agents, or changes how one has it. */
function GrantForm({
  space: { id: spaceId, grants, machine },
  agents,
  grant,
  close,
}: {
  space: Space
  agents: Agent[]
  /** How the only one of the agents has it already. */
  grant?: SpaceGrant
  close(): void
}) {
  const id = useId()
  const [picked, pick] = useState<string>()
  const [chosen, choose] = useState(grant?.mode)
  const [note, setNote] = useState(grant?.note ?? "")
  const agent = agents.length === 1 ? agents[0] : agents.find((a) => a.id === picked)
  // Somebody may have got it on another page meanwhile.
  const shared = grants.some((g) => g !== grant)
  const mode = shared ? AUTHORIZED : (chosen ?? EXCLUSIVE)
  const act = useAct((agentId: string) => {
    const to = { spaceId, agentId, mode, note }
    return grant ? api.changeGrant(to) : api.grantSpace(to)
  })
  const why = act.error ? refusal(act.error) : undefined
  const long = why?.kind === Refusal.NOTE

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (agent) act.mutate(agent.id, { onSuccess: close })
  }

  return (
    <form onSubmit={submit} className="grid grid-cols-[minmax(0,1fr)] gap-4">
      {!grant && agents.length > 1 && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
          <FieldLabel id={`${id}-agent`}>Agent</FieldLabel>
          <ToggleGroup
            aria-labelledby={`${id}-agent`}
            variant="outline"
            className="w-full flex-wrap"
            value={picked ? [picked] : []}
            // Pressing the chosen one again would leave none.
            onValueChange={([next]) => next && pick(next)}
          >
            {agents.map(({ id: value, name, hue }) => (
              <ToggleGroupItem
                key={value}
                value={value}
                className="h-9 max-w-full gap-2 max-md:h-11"
              >
                <Seal name={name} hue={hue} size={24} />
                <span className="truncate">{name}</span>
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
      {mode === AUTHORIZED && grant?.main && agent && (
        <Remark>{m.space_main_gone({ name: agent.name })}</Remark>
      )}
      {why && !long && <Why reason={why} />}
      <Actions>
        <Button type="submit" className="max-w-full max-md:h-11" disabled={!agent || act.isPending}>
          <span className="truncate">
            {grant
              ? m.space_save()
              : agent
                ? m.space_give_to({ name: agent.name })
                : m.space_give()}
          </span>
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
