import { Seal } from "@letterati/react"
import { useIsMutating } from "@tanstack/react-query"
import { createFileRoute, Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"

import { Beside, Column } from "@/columns"
import { isHere, useAgents } from "@/lib/agents"
import { size } from "@/lib/place"
import { portraitOf } from "@/lib/portrait"
import { grantText, useSpaces } from "@/lib/spaces"
import { locale } from "@/lib/look"
import { Missing } from "@/missing"
import { Actions } from "@/models"
import { Card, Line, lineOf, Page, Part, pressable } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import { GrantMode, type Space } from "@rpc/letterati/v1/spaces_pb"
import { Connectors } from "@/space-connectors"
import { LogPart } from "@/space-log"
import { deleting, SettingsPart } from "@/space-settings"
import { StatePart } from "@/space-state"
import { buttonVariants } from "@/ui/button"

export const Route = createFileRoute("/admin/spaces/$spaceId")({ component: One })

function One() {
  const { spaceId } = Route.useParams()
  const agents = useAgents()
  const { data, error, refetch, isFetching } = useSpaces()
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
      columns
    >
      {error && !data && (
        <div className="lg:p-4.5">
          <ReadFailed again={refetch} />
        </div>
      )}
      {space && (
        <Beside first>
          <Column place={1} label={m.space_about()}>
            <div className="grid grid-cols-[minmax(0,1fr)] gap-8 lg:p-4.5">
              <StatePart space={space} agents={agents} />
              {agents && <HoldersPart space={space} agents={agents} />}
              {(space.machine || space.kibotos) && <MachinePart space={space} />}
              {/* Whoever has it has them on the page of that agent. */}
              {space.grants.length === 0 && (
                <Card>
                  <Connectors space={space} />
                </Card>
              )}
              <SettingsPart space={space} />
            </div>
          </Column>
          {agents && <LogPart space={space} agents={agents} />}
        </Beside>
      )}
    </Page>
  )
}

/** Who has the Space, and who else can get it. Either is a matter between the
 * user and that agent, and is changed on its page. */
function HoldersPart({ space: { id, grants }, agents }: { space: Space; agents: Agent[] }) {
  const holders = grants.flatMap((grant) => {
    const agent = agents.find((a) => a.id === grant.agentId)
    return agent ? [{ grant, agent }] : []
  })
  const others = grants.some((g) => g.mode === GrantMode.EXCLUSIVE)
    ? []
    : agents.filter((a) => isHere(a) && grants.every((g) => g.agentId !== a.id))
  return (
    <Part title={m.space_holders()}>
      {holders.length > 0 ? (
        <Card>
          {holders.map(({ grant, agent }) => (
            <Link
              key={agent.id}
              to="/agents/$agentId/profile"
              params={{ agentId: agent.id }}
              className={cn(lineOf, pressable, "flex-nowrap")}
            >
              <span className="flex min-w-0 items-center gap-2.5">
                <Seal {...portraitOf(agent)} size={24} />
                <span className="truncate">{agent.name}</span>
              </span>
              <span className="flex shrink-0 items-center gap-2.5 text-muted-foreground">
                {grantText(grant)}
                <ChevronRight className="size-4" />
              </span>
            </Link>
          ))}
        </Card>
      ) : (
        <p className="ui text-pretty text-muted-foreground">
          {agents.length > 0 ? m.space_nobody() : m.admin_nobody()}
        </p>
      )}
      {others.length > 0 && (
        <Actions>
          {others.map(({ id: agentId, name }) => (
            <Link
              key={agentId}
              to="/agents/$agentId/profile"
              params={{ agentId }}
              search={{ give: id }}
              className={cn(buttonVariants({ variant: "outline" }), "max-w-full max-md:h-11")}
            >
              <span className="truncate">{m.space_give_to({ name })}</span>
            </Link>
          ))}
        </Actions>
      )}
    </Part>
  )
}

/** What is known of the machine: more while it is connected. */
const MachinePart = ({ space: { machine, container, kibotos } }: { space: Space }) => (
  <Part title={m.space_machine()}>
    <Card>
      {kibotos?.size && (
        <Line label={m.space_size()}>
          <span className="tabular-nums">
            {m.kibotos_size({
              cpus: kibotos.size.cpus,
              memory: kibotos.size.memoryMib / 1024,
              disk: kibotos.size.diskMib / 1024,
            })}
          </span>
        </Line>
      )}
      {kibotos?.zone && (
        <Line label={m.kibotos_zone()}>
          <span className="wrap-anywhere">{kibotos.zone}</span>
        </Line>
      )}
      {kibotos?.workspaceId && (
        <Line label={m.space_kibotos_id()}>
          <span className="code wrap-anywhere">{kibotos.workspaceId}</span>
        </Line>
      )}
      {machine && (
        <>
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
        </>
      )}
    </Card>
  </Part>
)
