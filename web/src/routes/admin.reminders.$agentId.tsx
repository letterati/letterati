import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { Seal } from "@letterati/react"
import { useQuery } from "@tanstack/react-query"
import { createFileRoute, Link } from "@tanstack/react-router"

import { date } from "@/letter"
import { useAgents } from "@/lib/agents"
import { transport } from "@/lib/core"
import { clockIn, when } from "@/lib/when"
import { Missing } from "@/missing"
import { Card, Page, Part } from "@/page"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import { type Reminder, ReminderService, Repeat } from "@rpc/letterati/v1/reminders_pb"

export const Route = createFileRoute("/admin/reminders/$agentId")({ component: One })

const api = createClient(ReminderService, transport)

/** What an agent wants to be woken for, to look at and not to change: another
 * hour is a matter between the two of them. */
function One() {
  const { agentId } = Route.useParams()
  const agents = useAgents()
  const agent = agents?.find((a) => a.id === agentId)
  const { data, error } = useQuery({
    queryKey: ["reminders", agentId],
    queryFn: ({ signal }) => api.listReminders({ agentId }, { signal }),
    // They come while the page is open.
    refetchInterval: 30_000,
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
      back="/admin/reminders"
      below
    >
      {error && !data && <p className="ui text-stuck">{m.reminders_failed()}</p>}
      {data && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-8">
          <Part title={m.reminders_pending()}>
            {data.pending.length > 0 ? (
              <Card>
                {data.pending.map((r) => (
                  <Entry key={r.number} of={r} agent={agent} />
                ))}
              </Card>
            ) : (
              <p className="ui text-muted-foreground">{m.reminders_none()}</p>
            )}
          </Part>
          {data.ended.length > 0 && (
            <Part title={m.reminders_ended()}>
              <Card>
                {data.ended.map((r) => (
                  <Entry key={r.number} of={r} agent={agent} />
                ))}
              </Card>
            </Part>
          )}
        </div>
      )}
    </Page>
  )
}

function Entry({ of, agent }: { of: Reminder; agent: Agent }) {
  const { preset, text, timeZone, roomId, roomTopic } = of
  // Those that are over stand in the order they ended.
  const time = of.endedAt ?? of.dueAt
  const at = time ? timestampMs(time) : 0
  const there = timeZone && clockIn(at, timeZone)
  const how = repeated(of)
  const link =
    "text-primary underline underline-offset-3 wrap-anywhere max-md:-my-2 max-md:inline-block max-md:py-3"
  return (
    <div className="grid gap-1.5 border-t px-4.5 py-3.5 first:border-t-0">
      <p className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
        <span className="ui-strong">{when(at)}</span>
        {of.overdue && <span className="label text-caution">{m.reminder_overdue()}</span>}
        {of.cancelled && (
          <span className="label text-muted-foreground">{m.reminder_cancelled()}</span>
        )}
        {how && <span className="label text-muted-foreground">{how}</span>}
        {there && (
          <span className="label text-muted-foreground">
            {m.reminder_there({ time: there, zone: timeZone })}
          </span>
        )}
      </p>
      {preset ? (
        <p className="ui text-muted-foreground">{m.reminder_preset()}</p>
      ) : (
        <>
          <p className="ui wrap-anywhere whitespace-pre-wrap">{text}</p>
          <p className="label flex flex-wrap items-baseline gap-x-2 text-muted-foreground">
            {m.reminder_where()}
            {roomId ? (
              <Link to="/rooms/$roomId" params={{ roomId }} className={link}>
                {roomTopic}
              </Link>
            ) : (
              <Link to="/agents/$agentId" params={{ agentId: agent.id }} className={link}>
                {m.space_log_alone({ name: agent.name })}
              </Link>
            )}
          </p>
        </>
      )}
    </div>
  )
}

const ways: Record<Repeat, (() => string) | undefined> = {
  [Repeat.UNSPECIFIED]: undefined,
  [Repeat.DAILY]: m.reminder_daily,
  [Repeat.WEEKDAYS]: m.reminder_weekdays,
  [Repeat.WEEKLY]: m.reminder_weekly,
  [Repeat.MONTHLY]: m.reminder_monthly,
}

function repeated({ repeat, until }: Reminder) {
  const how = ways[repeat]?.()
  if (!how || !until) return how
  return m.reminder_until({ how, day: date(Date.parse(until), "UTC") })
}
