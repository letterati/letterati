import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createFileRoute, Link } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { date } from "@/letter"
import { useReminders } from "@/lib/reminders"
import { clockIn, span, when } from "@/lib/when"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { PlaceLink } from "@/place"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import { type Reminder, Repeat } from "@rpc/letterati/v1/reminders_pb"

export const Route = createFileRoute("/admin/agents/$agentId/reminders")({ component: One })

function One() {
  const { agentId } = Route.useParams()
  return (
    <AgentPage id={agentId} about={m.reminders_title()}>
      {(agent) => <Reminders agent={agent} />}
    </AgentPage>
  )
}

/** What an agent wants to be woken for, to look at and not to change: another
 * hour is a matter between the two of them. */
function Reminders({ agent }: { agent: Agent }) {
  const { data, error, refetch } = useReminders(agent.id)
  if (!data) return error && <ReadFailed again={refetch} />
  return (
    <>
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
    </>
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
              <PlaceLink
                agentId={agent.id}
                id={roomId}
                of={{ ...of, topic: roomTopic }}
                className={link}
              />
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

function repeated({ repeat, every, until }: Reminder) {
  const how = every ? m.reminder_every({ time: span(Number(every.seconds)) }) : ways[repeat]?.()
  if (!how || !until) return how
  return m.reminder_until({ how, day: last(until) })
}

/** The last day or minute, by the clock it goes by and not by the one here. */
function last(until: string) {
  if (!until.includes("T")) return date(Date.parse(until), "UTC")
  const at = Date.parse(`${until}Z`)
  return `${date(at, "UTC")} ${clockIn(at, "UTC", true)}`
}
