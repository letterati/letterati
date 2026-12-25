import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { Fold } from "@/fold"
import { transport } from "@/lib/core"
import { Article } from "@/markdown"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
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
  const { data, error } = useQuery({
    queryKey: ["memory", agentId],
    queryFn: ({ signal }) => api.listMemories({ agentId }, { signal }),
  })
  if (!data) return error && <p className="ui text-stuck">{m.read_failed()}</p>
  return (
    <>
      <Part title={m.memory_list()}>
        {data.list ? (
          <Card>
            <Text of={data.list} blank={m.memory_empty()} />
            <Versions agentId={agentId} latest={data.list} />
          </Card>
        ) : (
          <p className="ui text-muted-foreground">{m.memory_empty()}</p>
        )}
      </Part>
      <Part title={m.memory_documents()}>
        {data.documents.length > 0 ? (
          <Card>
            {data.documents.map((d) => (
              <Fold key={d.name} label={d.name} at={d.at}>
                <Text of={d} />
                <Versions agentId={agentId} latest={d} />
              </Fold>
            ))}
          </Card>
        ) : (
          <p className="ui text-muted-foreground">{m.memory_no_documents()}</p>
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
    </>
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
  // A document has its time in its own line already.
  <Fold label={m.all_versions()} at={props.latest.name ? undefined : props.latest.at}>
    <AllVersions {...props} />
  </Fold>
)

function AllVersions({ agentId, latest: { name, version } }: { agentId: string; latest: Memory }) {
  const { data, error } = useQuery({
    // There are others once there is a newer one.
    queryKey: ["memory", agentId, name, version],
    queryFn: ({ signal }) => api.listMemoryVersions({ agentId, name }, { signal }),
  })
  if (error && !data) return <p className="ui px-4.5 py-3.5 text-stuck">{m.read_failed()}</p>
  return (
    <div className="pl-6">
      {data?.versions.map((v) => (
        <Fold key={v.version} label={m.memory_version({ version: v.version })} at={v.at}>
          <Text of={v} />
        </Fold>
      ))}
    </div>
  )
}
