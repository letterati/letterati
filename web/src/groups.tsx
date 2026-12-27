import { cn } from "cn"
import { Users } from "lucide-react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type Group,
  GroupAccess,
  type GroupAgent,
  type GroupDeafness,
  type ListGroupsResponse,
} from "@rpc/letterati/v1/groups_pb"

import { Entry, Folded, Limit } from "@/contact-parts"
import { useAgents } from "@/lib/agents"
import { groupName, setGroupWakes, type Standing, standingIn, useHearing } from "@/lib/groups"
import { platformName } from "@/lib/im"
import { Outside } from "@/messaging-parts"
import { Why } from "@/models"
import { Note } from "@/note"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

/** Stands for a group, which has no portrait of its own. */
export const Sign = ({ large = false }: { large?: boolean }) => (
  <span
    aria-hidden
    className={cn(
      "grid shrink-0 place-items-center rounded-full border border-input text-muted-foreground",
      large ? "size-7.5" : "size-6",
    )}
  >
    <Users className={large ? "size-4" : "size-3.25"} />
  </span>
)

/** The groups an agent is in. Those that others brought it into do not ask for the user:
 * they stand behind one line, and so do those that the user has blocked. */
export function Groups({
  agent,
  all: { groups, wakes, deaf },
  shown,
  show,
  leave,
}: {
  agent: Agent
  all: ListGroupsResponse
  /** Whether what stands behind the line is to be seen. */
  shown: boolean
  show(shown: boolean): void
  leave(): void
}) {
  const each = groups.flatMap((group) => {
    const here = group.agents.find((a) => a.agentId === agent.id)
    return here ? [{ group, here, standing: standingIn(here) }] : []
  })
  const blocked = each.filter(({ standing }) => standing === "blocked")
  const others = each.filter(
    ({ here }) => here.access === GroupAccess.UNSPECIFIED && !here.invitedByUser,
  )
  const folded = each.filter((one) => blocked.includes(one) || others.includes(one))
  const labels = [
    ...(others.length > 0 ? [m.groups_by_others({ count: others.length })] : []),
    ...(blocked.length > 0 ? [m.groups_blocked({ count: blocked.length })] : []),
  ]
  // Where it is in no group nobody minds that it would not hear.
  const matters = deaf.filter(({ name }) =>
    each.some(({ group, here }) => here.present && group.platform === name),
  )
  const row = (one: (typeof each)[number]) => (
    <Row key={one.group.id} {...one} agentId={agent.id} leave={leave} />
  )
  return (
    <Part title={m.groups_title()}>
      {matters.length > 0 && (
        // A note keeps its distance from what is below it by itself.
        <div className="-mb-3">
          {matters.map((one) => (
            <Deaf key={one.platform} agent={agent} of={one} />
          ))}
        </div>
      )}
      <Card>
        {each.filter((one) => !folded.includes(one)).map(row)}
        {folded.length > 0 && (
          <Folded label={labels.join(" · ")} shown={shown} show={show}>
            {folded.map(row)}
          </Folded>
        )}
        <Limit label={m.groups_limit()} wakes={wakes} keep={(to) => setGroupWakes(agent.id, to)} />
      </Card>
    </Part>
  )
}

/** Where an app on Feishu or Lark is given what it needs for groups. */
const granting = ({ name, account }: GroupDeafness) =>
  `https://open.${name === "Lark" ? "larksuite.com" : "feishu.cn"}/app/${encodeURIComponent(account)}/auth?q=im:message.group_msg,im:message.group_at_msg:readonly,im:chat:readonly,im:chat.members:write_only&op_from=openapi&token_type=tenant`

/** That a platform keeps from an agent what is said in groups, and what to do about it. */
function Deaf({ agent, of }: { agent: Agent; of: GroupDeafness }) {
  const check = useHearing(agent.id)
  const platform = platformName(of.name)
  const inBotFather = of.platform === "telegram"
  const text = inBotFather ? m.groups_deaf_telegram : m.groups_deaf_app
  return (
    <Note text={text({ name: agent.name, platform })}>
      {check.error ? (
        <Why reason={{ text: m.groups_check_failed() }} />
      ) : (
        // It would be gone if that had changed anything.
        check.isSuccess && <output className="ui text-muted-foreground">{m.groups_still()}</output>
      )}
      {!inBotFather && <Outside href={granting(of)}>{m.groups_grant()}</Outside>}
      <Button
        variant="outline"
        className="max-md:h-11"
        disabled={check.isPending}
        onClick={() => check.mutate()}
      >
        {m.groups_check()}
      </Button>
    </Note>
  )
}

/** What a group is called, where it is, and how it stands with the agent there. */
function Row({
  group,
  here,
  standing,
  agentId,
  leave,
}: {
  group: Group
  here: GroupAgent
  standing: Standing
  agentId: string
  leave(): void
}) {
  const agents = useAgents()
  // In the order they have everywhere, whoever was brought in first.
  const others = (agents ?? [])
    .filter(({ id }) => id !== agentId && group.agents.some((a) => a.agentId === id && a.present))
    .map(({ name }) => name)
  const how = {
    blocked: m.contact_blocked,
    left: m.group_left,
    muted: m.group_muted,
    undecided: undefined,
    allowed:
      others.length > 0
        ? () => m.group_there_too({ names: others.join(m.list_separator()) })
        : undefined,
  }[standing]
  return (
    <Entry
      to="/agents/$agentId/groups/$groupId"
      params={{ agentId, groupId: group.id }}
      onClick={leave}
      sign={<Sign />}
      name={groupName(group)}
      about={[platformName(group.platform), how ? how() : invited(here)]
        .filter(Boolean)
        .join(" · ")}
      waits={standing === "undecided" && here.invitedByUser ? m.nav_waiting() : undefined}
      unread={group.unread}
      at={group.lastMessageAt}
    />
  )
}

/** Who brought it in; nothing when the platform did not tell. */
const invited = ({ invitedByUser, inviter }: GroupAgent) =>
  invitedByUser ? m.group_by_you() : inviter && m.group_by({ name: inviter })
