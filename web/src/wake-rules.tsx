import { Switch } from "@letterati/react"
import { useMutation } from "@tanstack/react-query"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  WakeEvent,
  WakePlace,
  type WakeRule,
  WakeSpeaker,
  Waking,
} from "@rpc/letterati/v1/reminders_pb"

import { setSeesAgentlessRooms } from "@/lib/agents"
import { useWakeRules } from "@/lib/reminders"
import { span } from "@/lib/when"
import { Why } from "@/models"
import { Card, Line, lineOf, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { placeName } from "@/place"

/** What an agent decided on what wakes it, to look at and not to change. So the user can
 * tell a rule from a fault when it does not answer. Which rooms it may see besides its
 * own is for the user alone to say. */
export function WakeRulesPart({ agent }: { agent: Agent }) {
  const { data, error, refetch } = useWakeRules(agent.id)
  if (!data && !error) return null
  return (
    <Part title={m.wake_rules_title()}>
      {data ? (
        <Card>
          {data.own.map((r) => (
            <Line
              key={`${r.event} ${r.speaker} ${r.place} ${r.conversationId}`}
              label={named(r)}
              note={where(r)}
            >
              <How of={r} />
            </Line>
          ))}
          <Line label={m.wake_nap()}>
            <span className="text-muted-foreground">
              {data.napMinutes
                ? m.wake_nap_after({ time: span(data.napMinutes * 60) })
                : m.wake_nap_off()}
            </span>
          </Line>
        </Card>
      ) : (
        <ReadFailed again={refetch} />
      )}
      <Card>
        <SeesRooms agent={agent} />
      </Card>
    </Part>
  )
}

function SeesRooms({ agent }: { agent: Agent }) {
  const set = useMutation({ mutationFn: (sees: boolean) => setSeesAgentlessRooms(agent.id, sees) })
  return (
    <div className={lineOf}>
      <div className="grow">
        <Switch
          label={m.sees_agentless_rooms()}
          checked={set.isPending ? set.variables : agent.seesAgentlessRooms}
          disabled={set.isPending}
          onChange={(sees) => set.mutate(sees)}
        />
      </div>
      {set.error && <Why reason={{ text: m.models_failed() }} />}
    </div>
  )
}

const How = ({ of: { waking, quietSeconds, gapSeconds, maxGapSeconds } }: { of: WakeRule }) => (
  <span className="text-muted-foreground">
    {waking === Waking.NEVER
      ? m.wake_never()
      : waking === Waking.QUIET
        ? m.wake_quiet({ time: span(quietSeconds) })
        : waking !== Waking.SLOW
          ? m.wake_now()
          : maxGapSeconds
            ? m.wake_slower({ time: span(gapSeconds), most: span(maxGapSeconds) })
            : m.wake_slow({ time: span(gapSeconds) })}
  </span>
)

const names: Record<WakeEvent, () => string> = {
  [WakeEvent.UNSPECIFIED]: m.wake_on_all,
  [WakeEvent.MESSAGE]: m.wake_on_message,
  [WakeEvent.MESSAGE_TO_EVERYONE]: m.wake_on_everyone,
  [WakeEvent.CODING_AGENT]: m.wake_on_coding,
  [WakeEvent.NUDGE]: m.wake_on_nudge,
  [WakeEvent.REMINDER]: m.wake_on_reminder,
  [WakeEvent.COMMAND]: m.wake_on_command,
  [WakeEvent.PROGRAM]: m.wake_on_program,
  [WakeEvent.PASS_ON]: m.wake_on_pass,
  [WakeEvent.AWAY]: m.wake_on_away,
}

const speakers: Record<WakeSpeaker, (() => string) | undefined> = {
  [WakeSpeaker.UNSPECIFIED]: undefined,
  [WakeSpeaker.USER]: m.wake_by_user,
  [WakeSpeaker.GUEST]: m.wake_by_guest,
  [WakeSpeaker.AGENT]: m.wake_by_agent,
}

function named({ event, speaker }: WakeRule) {
  const who = speakers[speaker]?.()
  if (!who) return (names[event] ?? m.timeline_why_unknown)()
  return event === WakeEvent.MESSAGE
    ? m.wake_said_to_it({ who })
    : event === WakeEvent.MESSAGE_TO_EVERYONE
      ? m.wake_said_to_everyone({ who })
      : m.wake_said({ who })
}

const places: Record<WakePlace, () => string> = {
  [WakePlace.UNSPECIFIED]: m.wake_everywhere,
  [WakePlace.MAIN]: m.wake_in_main,
  [WakePlace.ROOMS]: m.wake_in_rooms,
  [WakePlace.PRIVATE]: m.wake_in_private,
  [WakePlace.GROUPS]: m.wake_in_groups,
}

function where(rule: WakeRule) {
  if (!rule.conversationId) return places[rule.place]()
  // Of the three only what a room is about does not say what kind of place it is.
  return rule.private || rule.group ? placeName(rule) : m.wake_in_room(rule)
}
