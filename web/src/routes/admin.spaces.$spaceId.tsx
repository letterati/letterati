import { useIsMutating } from "@tanstack/react-query"
import { createFileRoute } from "@tanstack/react-router"

import { useAgents } from "@/lib/agents"
import { size } from "@/lib/place"
import { useSpaces } from "@/lib/spaces"
import { locale } from "@/lib/look"
import { Missing } from "@/missing"
import { Card, Line, Page, Part } from "@/page"
import { m } from "@/paraglide/messages"
import type { Container, Machine } from "@rpc/letterati/v1/spaces_pb"
import { HoldersPart } from "@/space-holders"
import { LogPart } from "@/space-log"
import { deleting, SettingsPart } from "@/space-settings"
import { StatePart } from "@/space-state"

export const Route = createFileRoute("/admin/spaces/$spaceId")({ component: One })

function One() {
  const { spaceId } = Route.useParams()
  const agents = useAgents()
  const { data, error, isFetching } = useSpaces()
  // The core says that it is gone before it has answered the page that asked.
  const leaving = useIsMutating({ mutationKey: deleting(spaceId) }) > 0
  const space = data?.spaces.find((s) => s.id === spaceId)
  if (!space && data && !isFetching && !leaving) return <Missing />
  return (
    <Page
      key={spaceId}
      title={<span className="truncate">{space?.place?.name ?? m.spaces_title()}</span>}
      back="/admin/spaces"
      below
    >
      {error && !data && <p className="ui text-stuck">{m.spaces_failed()}</p>}
      {space && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-8">
          <StatePart space={space} agents={agents} />
          {agents && <HoldersPart space={space} agents={agents} />}
          {space.machine && <MachinePart machine={space.machine} container={space.container} />}
          <SettingsPart space={space} />
          {agents && <LogPart space={space} agents={agents} />}
        </div>
      )}
    </Page>
  )
}

const MachinePart = ({ machine, container }: { machine: Machine; container?: Container }) => (
  <Part title={m.space_machine()}>
    <Card>
      <Line label={m.space_system()}>
        <span>{machine.os}</span>
      </Line>
      <Line label={m.space_arch()}>
        <span>{machine.arch}</span>
      </Line>
      {container ? (
        <Line label={m.space_container()}>
          <span className="wrap-anywhere">{container.name}</span>
        </Line>
      ) : (
        <Line label={m.space_hostname()}>
          <span className="wrap-anywhere">{machine.hostname}</span>
        </Line>
      )}
      <Line label={m.space_user()}>
        <span className="wrap-anywhere">
          {machine.user} · {machine.administrator ? m.space_admin() : m.space_admin_not()}
        </span>
      </Line>
      <Line label={m.space_disk()}>
        <span className="tabular-nums">
          {m.space_disk_free({
            free: size(machine.diskFreeBytes, locale.get()),
            total: size(machine.diskTotalBytes, locale.get()),
          })}
        </span>
      </Line>
    </Card>
  </Part>
)
