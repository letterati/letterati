import type { Agent } from "@rpc/letterati/v1/agents_pb"
import { WakeEvent, WakePlace, type WakeRule, Waking } from "@rpc/letterati/v1/reminders_pb"

import { usePlatforms } from "@/lib/im"
import { useWakeRules } from "@/lib/reminders"
import { span } from "@/lib/when"
import { Card, Line, Part } from "@/page"
import { m } from "@/paraglide/messages"

/** What wakes an agent and how soon, to look at and not to change: the agent decides
 * it. So the user can tell a rule from a fault when it does not answer. */
export function WakeRulesPart({ agent: { id: agentId } }: { agent: Agent }) {
  const { data, error } = useWakeRules(agentId)
  // Without an account on a messaging platform nobody else can write to it.
  const reached = usePlatforms(agentId).data?.platforms.some((p) => p.account)
  if (!data)
    return (
      error && (
        <Part title={m.wake_rules_title()}>
          <p className="ui text-stuck">{m.read_failed()}</p>
        </Part>
      )
    )
  const { own, defaults, napMinutes } = data
  // One of its own for everywhere leaves nothing to the default.
  const left = defaults.filter(
    ({ event }) =>
      (reached || event !== WakeEvent.OUTSIDE) &&
      !own.some(
        (r) =>
          !r.conversationId &&
          r.place === WakePlace.UNSPECIFIED &&
          (r.event === event || r.event === WakeEvent.UNSPECIFIED),
      ),
  )
  return (
    <Part title={m.wake_rules_title()}>
      <Card>
        {own.map((r) => (
          <Line key={`${r.event} ${r.place} ${r.conversationId}`} label={named(r)} note={where(r)}>
            <How of={r} />
          </Line>
        ))}
        {left.map((r) => (
          <Line key={r.event} label={named(r)} note={own.length > 0 ? m.wake_default() : undefined}>
            <How of={r} />
          </Line>
        ))}
        <Line label={m.wake_nap()}>
          <span className="text-muted-foreground">
            {napMinutes ? m.wake_nap_after({ time: span(napMinutes * 60) }) : m.wake_nap_off()}
          </span>
        </Line>
      </Card>
    </Part>
  )
}

const How = ({ of: { waking, quietSeconds } }: { of: WakeRule }) => (
  <span className="text-muted-foreground">
    {waking === Waking.NEVER
      ? m.wake_never()
      : waking === Waking.QUIET
        ? m.wake_quiet({ time: span(quietSeconds) })
        : m.wake_now()}
  </span>
)

const names: Record<WakeEvent, () => string> = {
  [WakeEvent.UNSPECIFIED]: m.wake_on_all,
  [WakeEvent.MESSAGE]: m.wake_on_message,
  [WakeEvent.OUTSIDE]: m.wake_on_outside,
  [WakeEvent.CODING_AGENT]: m.wake_on_coding,
  [WakeEvent.NUDGE]: m.wake_on_nudge,
  [WakeEvent.REMINDER]: m.wake_on_reminder,
  [WakeEvent.COMMAND]: m.wake_on_command,
  [WakeEvent.PASS_ON]: m.wake_on_pass,
  [WakeEvent.AWAIT]: m.wake_on_await,
}

const named = ({ event }: WakeRule) => (names[event] ?? m.timeline_why_unknown)()

const places: Record<WakePlace, () => string> = {
  [WakePlace.UNSPECIFIED]: m.wake_everywhere,
  [WakePlace.MAIN]: m.wake_in_main,
  [WakePlace.ROOMS]: m.wake_in_rooms,
  [WakePlace.PRIVATE]: m.wake_in_private,
}

function where({ place, conversationId, topic, private: chat }: WakeRule) {
  if (!conversationId) return places[place]()
  return chat ? m.private_with({ name: topic }) : m.wake_in_room({ topic })
}
