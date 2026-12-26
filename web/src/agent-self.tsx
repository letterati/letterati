import { Code, ConnectError } from "@connectrpc/connect"
import { useMutation, useQuery } from "@tanstack/react-query"
import { type SubmitEvent, useId, useState } from "react"

import type { Agent, AgentVersion } from "@rpc/letterati/v1/agents_pb"

import { Fold } from "@/fold"
import { api, change } from "@/lib/agents"
import { begin, changed, follow, isPast, touched } from "@/lib/self"
import { Actions, Why } from "@/models"
import { Card } from "@/page"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import { Field, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/ui/input-group"
import { Textarea } from "@/ui/textarea"

/** As the core counts it. */
const longestName = 60
const longestHandle = 32
const longestAbout = 50_000

const reasons: Partial<Record<Code, () => string>> = {
  // The page lets nothing else be wrong.
  [Code.InvalidArgument]: m.agent_handle_wrong,
  [Code.OutOfRange]: m.agent_handle_reserved,
  [Code.AlreadyExists]: m.agent_taken,
}

/** Who an agent is, to be changed, and who it has been. */
export function AgentSelf({ agent }: { agent: Agent }) {
  const [now, setNow] = useState(() => begin(agent))
  // It may change itself while one writes.
  if (isPast(now, agent)) setNow(follow(now, agent))
  const { to, from, clash } = now
  const set = (part: Partial<typeof to>) => {
    setNow({ ...now, to: { ...to, ...part } })
    save.reset()
  }
  const save = useMutation({
    mutationFn: () => {
      const { handle, ...self } = to
      return change({
        agentId: agent.id,
        version: from.version,
        ...self,
        // Another page may have given it another one meanwhile.
        ...(touched(now, "handle") && { handle: handle.trim() }),
      })
    },
  })
  const code = save.error && ConnectError.from(save.error).code
  const moved = code === Code.Aborted
  const why = code && reasons[code]
  const name = useId()
  const handle = useId()
  const user = useId()
  const about = useId()

  function submit(event: SubmitEvent) {
    event.preventDefault()
    save.mutate()
  }

  return (
    <Card>
      <form onSubmit={submit} className="grid grid-cols-[minmax(0,1fr)] gap-4 px-4.5 py-4.5">
        <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,14rem),1fr))] gap-4">
          <Field>
            <FieldLabel htmlFor={name}>{m.first_name()}</FieldLabel>
            <Input
              id={name}
              value={to.name}
              maxLength={longestName}
              autoComplete="off"
              className="max-md:h-11"
              aria-invalid={code === Code.AlreadyExists && touched(now, "name")}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor={handle}>{m.agent_handle()}</FieldLabel>
            <InputGroup className="max-md:h-11">
              <InputGroupAddon>@</InputGroupAddon>
              <InputGroupInput
                id={handle}
                value={to.handle}
                maxLength={longestHandle}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                className="max-md:h-11"
                aria-invalid={!!why && touched(now, "handle")}
                onChange={(e) =>
                  set({ handle: e.target.value.toLowerCase().replace(/^[@＠]/, "") })
                }
              />
            </InputGroup>
          </Field>
          <Field>
            <FieldLabel htmlFor={user}>{m.agent_calls_you()}</FieldLabel>
            <Input
              id={user}
              value={to.userName}
              maxLength={longestName}
              autoComplete="off"
              className="max-md:h-11"
              onChange={(e) => set({ userName: e.target.value })}
            />
          </Field>
        </div>
        <Field>
          <FieldLabel htmlFor={about}>{m.first_who()}</FieldLabel>
          <Textarea
            id={about}
            value={to.about}
            maxLength={longestAbout}
            placeholder={m.first_who_hint()}
            className="max-h-[60vh] min-h-32"
            onChange={(e) => set({ about: e.target.value })}
          />
        </Field>
        <p className="caption text-pretty text-muted-foreground">{m.agent_counts()}</p>
        {(clash && changed(now)) || moved ? (
          <p role="alert" className="ui text-pretty text-caution">
            {m.agent_moved({ name: from.name })}
          </p>
        ) : (
          save.error && <Why reason={{ text: (why ?? m.models_failed)() }} />
        )}
        <Actions>
          <Button
            type="submit"
            className="max-md:h-11"
            disabled={save.isPending || !to.name.trim() || !changed(now)}
          >
            {m.space_save()}
          </Button>
        </Actions>
      </form>
      {agent.version > 1 && (
        <Fold label={m.all_versions()}>
          <Versions agent={agent} />
        </Fold>
      )}
    </Card>
  )
}

const by = ({ version, bySelf }: AgentVersion) =>
  version === 1
    ? m.agent_version_letter()
    : bySelf
      ? m.agent_version_self({ version })
      : m.agent_version_you({ version })

function Versions({ agent: { id: agentId, version } }: { agent: Agent }) {
  const { data, error } = useQuery({
    // There are others once there is a newer one.
    queryKey: ["agent", agentId, version],
    queryFn: ({ signal }) => api.listVersions({ agentId }, { signal }),
  })
  if (error && !data) return <p className="ui px-4.5 py-3.5 text-stuck">{m.read_failed()}</p>
  return (
    <div className="pl-6">
      {data?.versions.map((v) => (
        <Fold key={v.version} label={by(v)} at={v.at}>
          <dl className="ui grid gap-3 px-4.5 py-3.5 wrap-anywhere">
            <Was label={m.first_name()} text={v.name} />
            <Was label={m.agent_calls_you()} text={v.userName} />
            <Was label={m.first_who()} text={v.about} />
          </dl>
        </Fold>
      ))}
    </div>
  )
}

const Was = ({ label, text }: { label: string; text: string }) =>
  text && (
    <div className="grid gap-0.5">
      <dt className="caption text-muted-foreground">{label}</dt>
      <dd className="whitespace-pre-wrap">{text}</dd>
    </div>
  )
