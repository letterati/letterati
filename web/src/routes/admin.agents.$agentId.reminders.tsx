import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createFileRoute, Link } from "@tanstack/react-router"
import { cn } from "cn"

import { AgentPage } from "@/agent-page"
import { Beside, Column } from "@/columns"
import { Group } from "@/kept"
import { date } from "@/letter"
import { useReminders } from "@/lib/reminders"
import { clockIn, dayNamed, span, timeOf } from "@/lib/when"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { PlaceLink } from "@/place"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import { type Reminder, Repeat } from "@rpc/letterati/v1/reminders_pb"

export const Route = createFileRoute("/admin/agents/$agentId/reminders")({ component: One })

function One() {
  const { agentId } = Route.useParams()
  return (
    <AgentPage id={agentId} about={m.reminders_title()} columns>
      {(agent) => <Reminders agent={agent} />}
    </AgentPage>
  )
}

/** What an agent wants to be woken for, to look at and not to change: another
 * hour is a matter between the two of them. What is to come stands under its day, as in a
 * diary, and what is over beside it. */
function Reminders({ agent }: { agent: Agent }) {
  const { data, error, refetch } = useReminders(agent.id)
  if (!data)
    return (
      error && (
        <div className="lg:p-4.5">
          <ReadFailed again={refetch} />
        </div>
      )
    )
  return (
    <Beside>
      <Days
        place={1}
        title={m.reminders_pending()}
        of={data.pending}
        none={m.reminders_none()}
        agent={agent}
      />
      <Days
        place={2}
        title={m.reminders_ended()}
        of={data.ended}
        none={m.reminders_none_ended()}
        agent={agent}
      />
    </Beside>
  )
}

/** Those that are over stand in the order they ended. */
const timeOfIt = ({ endedAt, dueAt }: Reminder) => {
  const time = endedAt ?? dueAt
  return time ? timestampMs(time) : 0
}

function Days({
  place,
  title,
  of,
  none,
  agent,
}: {
  place: 1 | 2
  title: string
  of: Reminder[]
  none: string
  agent: Agent
}) {
  // What should have come and did not is before all days.
  const late = of.filter((r) => r.overdue)
  const days = Map.groupBy(
    of.filter((r) => !r.overdue),
    (r) => dayNamed(timeOfIt(r)),
  )
  const entry = (r: Reminder) => <Entry key={r.number} of={r} agent={agent} />
  return (
    <Column
      place={place}
      label={title}
      head={<h2 className="ui-strong flex min-h-13 items-center lg:px-4.5">{title}</h2>}
      className="max-lg:border max-lg:bg-card"
    >
      {of.length === 0 && <p className="ui px-4.5 py-3 text-muted-foreground">{none}</p>}
      {late.length > 0 && <Group title={m.reminder_overdue()}>{late.map(entry)}</Group>}
      {[...days].map(([day, these]) => (
        <Group key={day} title={day}>
          {these.map(entry)}
        </Group>
      ))}
    </Column>
  )
}

function Entry({ of, agent }: { of: Reminder; agent: Agent }) {
  const { preset, text, timeZone, roomId, roomTopic } = of
  const at = timeOfIt(of)
  const there = timeZone && clockIn(at, timeZone)
  const how = repeated(of)
  const link =
    "text-primary underline decoration-border underline-offset-3 wrap-anywhere hover:decoration-current max-md:-my-2 max-md:inline-block max-md:py-3"
  return (
    <div className="grid gap-x-5 gap-y-1 border-b px-4.5 py-3 sm:grid-cols-[4.5rem_minmax(0,1fr)]">
      <p className={cn("ui-strong tabular-nums", of.overdue && "text-caution")}>{timeOf(at)}</p>
      <div className="grid min-w-0 gap-1">
        <p
          className={cn(
            "ui max-w-prose wrap-anywhere whitespace-pre-wrap",
            (preset || of.cancelled) && "text-muted-foreground",
          )}
        >
          {preset ? m.reminder_preset() : text}
        </p>
        <p className="label flex flex-wrap items-baseline gap-x-4 gap-y-0.5 text-muted-foreground">
          {/* It stands under no day. */}
          {of.overdue && <span>{dayNamed(at)}</span>}
          {of.cancelled && <span>{m.reminder_cancelled()}</span>}
          {how && <span>{how}</span>}
          {there && <span>{m.reminder_there({ time: there, zone: timeZone })}</span>}
          {!preset && (
            <span className="flex min-w-0 flex-wrap items-baseline gap-x-2">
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
            </span>
          )}
        </p>
      </div>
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
