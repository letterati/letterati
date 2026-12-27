import { Code, ConnectError } from "@connectrpc/connect"
import { useMutation } from "@tanstack/react-query"
import { type SubmitEvent, useId, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { GetGroupMemoryResponse } from "@rpc/letterati/v1/groups_pb"

import { Fold } from "@/fold"
import { begin, changed, follow } from "@/lib/group-memory"
import { setGroupMemory, useGroupMemory } from "@/lib/groups"
import { Actions, Why } from "@/models"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import { Textarea } from "@/ui/textarea"
import { Versions } from "@/versions"

/** What an agent keeps about a group, which the user can change as well. */
export function GroupMemory({ agent, id }: { agent: Agent; id: string }) {
  const { data, error } = useGroupMemory(id, agent.id)
  const title = m.group_memory({ name: agent.name })
  return (
    <Part title={title}>
      {data ? (
        <Card>
          <Kept title={title} agent={agent} id={id} all={data} />
        </Card>
      ) : (
        error && <p className="ui text-stuck">{m.read_failed()}</p>
      )}
    </Part>
  )
}

const nothing = { text: "", version: 0 }

function Kept({
  title,
  agent: { id: agentId, name },
  id,
  all: { versions, max },
}: {
  title: string
  agent: Agent
  id: string
  all: GetGroupMemoryResponse
}) {
  const about = useId()
  const latest = versions[0] ?? nothing
  const [now, setNow] = useState(() => begin(latest))
  const save = useMutation({
    mutationFn: (text: string) => setGroupMemory({ id, agentId }, text, now.from.version),
  })
  // The agent may change it while one writes.
  if (now.from.version !== latest.version) setNow(follow(now, latest, save.variables))
  const { to, clash } = now
  const moved = !!save.error && ConnectError.from(save.error).code === Code.Aborted
  const length = [...to].length

  function submit(event: SubmitEvent) {
    event.preventDefault()
    save.mutate(to)
  }

  return (
    <>
      <form onSubmit={submit} className="grid grid-cols-[minmax(0,1fr)] gap-3 px-4.5 py-4.5">
        <Textarea
          aria-label={title}
          aria-describedby={about}
          aria-invalid={length > max || undefined}
          value={to}
          className="max-h-[60vh] min-h-40"
          onChange={(e) => {
            setNow({ ...now, to: e.target.value })
            // What the agent has changed meanwhile stays said.
            if (!save.isPending) save.reset()
          }}
        />
        <p id={about} className="remark text-pretty text-muted-foreground">
          {m.group_memory_about({ name })}
        </p>
        {length > max ? (
          <Why reason={{ text: m.group_memory_long({ count: length, max }) }} />
        ) : (clash && changed(now)) || moved ? (
          <p role="alert" className="ui text-pretty text-caution">
            {m.group_memory_moved()}
          </p>
        ) : (
          save.error && <Why reason={{ text: m.models_failed() }} />
        )}
        <Actions>
          <Button
            type="submit"
            className="max-md:h-11"
            disabled={save.isPending || length > max || !changed(now)}
          >
            {m.space_save()}
          </Button>
        </Actions>
      </form>
      {versions.length > 1 && (
        <Fold label={m.group_versions()}>
          <Versions
            versions={versions.map((v) => ({ ...v, restoredVersion: 0 }))}
            by={({ version }) => m.memory_version({ version })}
            same={({ text }) => text === latest.text}
            restore={({ text }) => setGroupMemory({ id, agentId }, text, latest.version)}
            compares={false}
          >
            {({ text }) =>
              text ? (
                <p className="ui wrap-anywhere whitespace-pre-wrap">{text}</p>
              ) : (
                <p className="ui text-muted-foreground">{m.memory_blank()}</p>
              )
            }
          </Versions>
        </Fold>
      )}
    </>
  )
}
