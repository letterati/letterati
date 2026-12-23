import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { Seal } from "@letterati/react"
import { useQuery } from "@tanstack/react-query"
import { createFileRoute } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { type ReactNode, useState } from "react"

import { useAgents } from "@/lib/agents"
import { transport } from "@/lib/core"
import { when } from "@/lib/when"
import { Missing } from "@/missing"
import { Card, lineOf, pressable, Page } from "@/page"
import { m } from "@/paraglide/messages"
import { type Memory, MemoryService } from "@rpc/letterati/v1/memory_pb"

export const Route = createFileRoute("/admin/memory/$agentId")({ component: One })

const api = createClient(MemoryService, transport)

/** What an agent keeps for itself, to look at and not to change. */
function One() {
  const { agentId } = Route.useParams()
  const agents = useAgents()
  const agent = agents?.find((a) => a.id === agentId)
  const { data, error } = useQuery({
    queryKey: ["memory", agentId],
    queryFn: ({ signal }) => api.listMemories({ agentId }, { signal }),
  })
  if (!agents) return null
  if (!agent) return <Missing />
  return (
    <Page
      key={agentId}
      title={
        <>
          <Seal name={agent.name} hue={agent.hue} size={24} />
          <span className="truncate">{agent.name}</span>
        </>
      }
      back="/admin/memory"
      below
    >
      {error && !data && <p className="ui text-stuck">{m.memory_failed()}</p>}
      {data && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-8">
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
        </div>
      )}
    </Page>
  )
}

const Part = ({ title, children }: { title: string; children: ReactNode }) => (
  <section aria-label={title} className="grid grid-cols-[minmax(0,1fr)] gap-3">
    <h2 className="ui-strong">{title}</h2>
    {children}
  </section>
)

const Text = ({ of, blank = m.memory_blank() }: { of: Memory; blank?: string }) =>
  of.text ? (
    <p className="ui px-4.5 py-3.5 wrap-anywhere whitespace-pre-wrap">{of.text}</p>
  ) : (
    <p className="ui px-4.5 py-3.5 text-muted-foreground">{blank}</p>
  )

/** A line that opens what stands below it, which is not read before. */
function Fold({ label, at, children }: { label: string; at?: Memory["at"]; children: ReactNode }) {
  const [shown, setShown] = useState(false)
  return (
    <div className="border-t first:border-t-0">
      <button
        type="button"
        aria-expanded={shown}
        onClick={() => setShown(!shown)}
        className={cn(lineOf, pressable, "w-full flex-nowrap text-left")}
      >
        <span className="flex min-w-0 items-center gap-2">
          <ChevronRight
            className={cn("size-4 shrink-0 text-muted-foreground", shown && "rotate-90")}
          />
          <span className="min-w-0 wrap-anywhere">{label}</span>
        </span>
        {at && (
          <span className="label shrink-0 text-muted-foreground">{when(timestampMs(at))}</span>
        )}
      </button>
      {shown && <div className="border-t">{children}</div>}
    </div>
  )
}

const Versions = (props: { agentId: string; latest: Memory }) => (
  // A document has its time in its own line already.
  <Fold label={m.memory_versions()} at={props.latest.name ? undefined : props.latest.at}>
    <AllVersions {...props} />
  </Fold>
)

function AllVersions({ agentId, latest: { name, version } }: { agentId: string; latest: Memory }) {
  const { data, error } = useQuery({
    // There are others once there is a newer one.
    queryKey: ["memory", agentId, name, version],
    queryFn: ({ signal }) => api.listMemoryVersions({ agentId, name }, { signal }),
  })
  if (error && !data) return <p className="ui px-4.5 py-3.5 text-stuck">{m.memory_failed()}</p>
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
