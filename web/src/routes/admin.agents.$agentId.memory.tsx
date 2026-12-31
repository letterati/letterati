import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { Fold } from "@/fold"
import { transport } from "@/lib/core"
import { platformName } from "@/lib/im"
import { usePublicMemory } from "@/lib/public-memory"
import { Article } from "@/markdown"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { type Memory, MemoryService } from "@rpc/letterati/v1/memory_pb"

export const Route = createFileRoute("/admin/agents/$agentId/memory")({ component: One })

const api = createClient(MemoryService, transport)

function One() {
  const { agentId } = Route.useParams()
  return (
    <AgentPage id={agentId} about={m.memory_title()}>
      {() => <Kept agentId={agentId} />}
    </AgentPage>
  )
}

/** What an agent keeps for itself, to look at and not to change. */
function Kept({ agentId }: { agentId: string }) {
  const { data, error, refetch } = useQuery({
    queryKey: ["memory", agentId],
    queryFn: ({ signal }) => api.listMemories({ agentId }, { signal }),
  })
  if (!data) return error && <ReadFailed again={refetch} />
  return (
    <>
      <Part title={m.memory_private()}>
        {data.private ? (
          <Card>
            <Text of={data.private} blank={m.memory_empty()} />
            <Versions agentId={agentId} latest={data.private} />
          </Card>
        ) : (
          <p className="ui text-muted-foreground">{m.memory_empty()}</p>
        )}
      </Part>
      <Public agentId={agentId} />
      <Part title={m.memory_notes()}>
        {data.notes.length > 0 ? (
          <Card>
            {data.notes.map((d) => (
              <Fold key={d.name} label={d.name} at={d.at}>
                <Text of={d} />
                <Versions agentId={agentId} latest={d} />
              </Fold>
            ))}
          </Card>
        ) : (
          <p className="ui text-muted-foreground">{m.memory_no_notes()}</p>
        )}
      </Part>
      {data.gone.length > 0 && (
        <Part title={m.memory_gone()}>
          <Card>
            {data.gone.map((d) => (
              <Fold key={d.name} label={d.name} at={d.at}>
                <AllVersions agentId={agentId} latest={d} />
              </Fold>
            ))}
          </Card>
        </Part>
      )}
      <People agentId={agentId} />
    </>
  )
}

/** What it keeps for all of its conversations. The user changes it on the agent's page. */
function Public({ agentId }: { agentId: string }) {
  const { data, error, refetch } = usePublicMemory(agentId)
  if (error && !data) return <ReadFailed again={refetch} />
  const latest = data?.versions[0]
  if (!latest) return null
  return (
    <Part title={m.public_memory()}>
      <Card>
        <Text of={latest} />
        <Fold label={m.all_versions()} at={latest.at}>
          <Each of={data.versions} />
        </Fold>
      </Card>
    </Part>
  )
}

/** What it keeps about each person it has a private chat with. */
function People({ agentId }: { agentId: string }) {
  const { data, error, refetch } = useQuery({
    queryKey: ["memory", agentId, "people"],
    queryFn: ({ signal }) => api.listPersonMemories({ agentId }, { signal }),
  })
  if (error && !data) return <ReadFailed again={refetch} />
  if (!data?.people.length) return null
  return (
    <Part title={m.memory_people()}>
      <Card>
        {data.people.map(({ personId, name, handle, platform, memory }) => (
          <Fold
            key={personId}
            label={name}
            note={[handle && `@${handle}`, platformName(platform)].filter(Boolean).join(" · ")}
            at={memory!.at}
          >
            <Text of={memory!} />
            <Fold label={m.all_versions()}>
              <AllVersions agentId={agentId} latest={memory!} personId={personId} />
            </Fold>
          </Fold>
        ))}
      </Card>
    </Part>
  )
}

const Text = ({ of, blank = m.memory_blank() }: { of: Memory; blank?: string }) =>
  of.text ? (
    <div className="px-4.5 py-3.5">
      <Article>{of.text}</Article>
    </div>
  ) : (
    <p className="ui px-4.5 py-3.5 text-muted-foreground">{blank}</p>
  )

const Versions = (props: { agentId: string; latest: Memory }) => (
  // A note has its time in its own line already.
  <Fold label={m.all_versions()} at={props.latest.name ? undefined : props.latest.at}>
    <AllVersions {...props} />
  </Fold>
)

function AllVersions({
  agentId,
  latest: { name, version },
  personId,
}: {
  agentId: string
  latest: Memory
  /** Whom it is about, if it is about somebody. */
  personId?: string
}) {
  const { data, error, refetch } = useQuery({
    // There are others once there is a newer one.
    queryKey: ["memory", agentId, personId ?? "", name, version],
    queryFn: async ({ signal }) => {
      const { versions } = personId
        ? await api.listPersonMemoryVersions({ agentId, personId }, { signal })
        : await api.listMemoryVersions({ agentId, name }, { signal })
      return versions
    },
  })
  if (error && !data) return <ReadFailed className="px-4.5 py-3.5" again={refetch} />
  return <Each of={data ?? []} />
}

const Each = ({ of }: { of: Memory[] }) => (
  <div className="pl-6">
    {of.map((v) => (
      <Fold key={v.version} label={m.memory_version({ version: v.version })} at={v.at}>
        <Text of={v} />
      </Fold>
    ))}
  </div>
)
