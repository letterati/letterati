import { Code, ConnectError } from "@connectrpc/connect"
import { useMutation } from "@tanstack/react-query"
import { type SubmitEvent, useId, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { GetPublicMemoryResponse } from "@rpc/letterati/v1/memory_pb"

import { Fold } from "@/fold"
import { begin, changed, follow } from "@/lib/shared-memory"
import { setGroupMemory, useGroupMemory } from "@/lib/groups"
import { setPublicMemory, usePublicMemory } from "@/lib/public-memory"
import { Actions, Why } from "@/models"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { Button } from "@/ui/button"
import { Textarea } from "@/ui/textarea"
import { Versions } from "@/versions"

/** What an agent keeps about a group. */
export function GroupMemory({ agent: { id: agentId, name }, id }: { agent: Agent; id: string }) {
  return (
    <SharedMemory
      title={m.group_memory({ name })}
      about={m.group_memory_about({ name })}
      kept={useGroupMemory(id, agentId)}
      set={(text, basedOn) => setGroupMemory({ id, agentId }, text, basedOn)}
    />
  )
}

/** What an agent keeps for all of its conversations. */
export function PublicMemory({ agent: { id, name } }: { agent: Agent }) {
  return (
    <SharedMemory
      title={m.public_memory()}
      about={m.public_memory_about({ name })}
      kept={usePublicMemory(id)}
      set={(text, basedOn) => setPublicMemory(id, text, basedOn)}
    />
  )
}

interface Words {
  title: string
  /** Where it counts, and who else changes it. */
  about: string
  /** Writes a text in its place, from the version that one saw. */
  set(text: string, basedOn: number): Promise<unknown>
}

/** What an agent keeps for itself and the user can change as well. */
function SharedMemory({
  kept: { data, error, refetch },
  ...words
}: Words & { kept: { data?: All; error: unknown; refetch(): unknown } }) {
  return (
    <Part title={words.title}>
      {data ? (
        <Card>
          <Kept {...words} all={data} />
        </Card>
      ) : (
        !!error && <ReadFailed again={refetch} />
      )}
    </Part>
  )
}

/** All there were, the newest first, and how many characters it may have. */
type All = Pick<GetPublicMemoryResponse, "versions" | "max">

const nothing = { text: "", version: 0 }

function Kept({ title, about, set, all: { versions, max } }: Words & { all: All }) {
  const described = useId()
  const latest = versions[0] ?? nothing
  const [now, setNow] = useState(() => begin(latest))
  const save = useMutation({
    mutationFn: (text: string) => set(text, now.from.version),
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
          aria-describedby={described}
          aria-invalid={length > max || undefined}
          value={to}
          className="max-h-[60vh] min-h-40"
          onChange={(e) => {
            setNow({ ...now, to: e.target.value })
            // What the agent has changed meanwhile stays said.
            if (!save.isPending) save.reset()
          }}
        />
        <p id={described} className="remark text-pretty text-muted-foreground">
          {about}
        </p>
        {length > max ? (
          <Why reason={{ text: m.shared_memory_long({ count: length, max }) }} />
        ) : (clash && changed(now)) || moved ? (
          <p role="alert" className="ui text-pretty text-caution">
            {m.shared_memory_moved()}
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
            by={({ version, byUser }) =>
              byUser ? m.agent_version_you({ version }) : m.agent_version_self({ version })
            }
            same={({ text }) => text === latest.text}
            restore={({ text }) => set(text, latest.version)}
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
