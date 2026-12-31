import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useId, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import { type Group, GroupAccess as Access, type GroupAgent } from "@rpc/letterati/v1/groups_pb"

import { Ask, Choose, Waiting } from "@/contact-parts"
import { GroupMemory } from "@/shared-memory"
import { Sign } from "@/groups"
import { groupName, standingIn, useGroup, useGroupAccess } from "@/lib/groups"
import { platformName } from "@/lib/im"
import { dayOf } from "@/lib/when"
import { Missing } from "@/missing"
import { Why } from "@/models"
import { Card, Line, Page, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { Button } from "@/ui/button"

/** What holds for one agent in a group, and what it keeps about it. */
export function GroupSettings({ agent, id }: { agent: Agent; id: string }) {
  const { group, failed, again } = useGroup(id)
  if (failed) return <ReadFailed className="p-6" again={again} />
  if (group === undefined) return null
  const here = group?.agents.find((a) => a.agentId === agent.id)
  if (!group || !here) return <Missing />
  const { name } = agent
  return (
    <Page
      back="/agents/$agentId/groups/$groupId"
      below
      title={
        <>
          <Sign />
          <span className="truncate">{groupName(group)}</span>
          <span className="shrink-0 text-muted-foreground">{m.group_settings()}</span>
        </>
      }
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-8">
        <Part title={m.group_agent_there({ name })}>
          <Card>
            <State agent={agent} here={here} group={group} />
            <Line label={m.group_platform()}>
              <span className="text-muted-foreground">{platformName(group.platform)}</span>
            </Line>
            <Line label={m.group_inviter()}>
              <span className="text-muted-foreground wrap-anywhere">{invited(here)}</span>
            </Line>
          </Card>
        </Part>
        <GroupMemory agent={agent} id={id} />
      </div>
    </Page>
  )
}

function invited({ invitedByUser, inviter, joinedAt }: GroupAgent) {
  const who = invitedByUser ? m.reply_you() : inviter || m.group_inviter_unknown()
  return joinedAt ? m.group_invited_on({ who, date: dayOf(timestampMs(joinedAt)) }) : who
}

type Chosen = "allowed" | "muted" | "blocked"
const accesses: Record<Chosen, Access> = {
  allowed: Access.ALLOWED,
  muted: Access.MUTED,
  blocked: Access.BLOCKED,
}
const chosen: Partial<Record<Access, Chosen>> = {
  [Access.ALLOWED]: "allowed",
  [Access.MUTED]: "muted",
}

/** Whether the agent takes part. Blocking has it leave the group, so that is asked once
 * more. Taking that back decides nothing, for it has to be brought in again first. */
function State({ agent, here, group }: { agent: Agent; here: GroupAgent; group: Group }) {
  const { name } = agent
  const label = useId()
  const [asked, setAsked] = useState(false)
  const set = useGroupAccess(group.id, agent.id)
  const change = (to: Access) => set.mutate(to, { onSuccess: () => setAsked(false) })
  const standing = standingIn(here)
  const now = {
    allowed: m.group_wakes,
    muted: m.group_is_shut,
    undecided: m.group_is_shut,
    left: m.group_is_left,
    blocked: m.group_is_blocked,
  }[standing]
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-4.5 py-3">
      <div className="ui flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <span className="flex items-center gap-2.5">
          <span id={label}>{m.group_state()}</span>
          {standing === "undecided" && <Waiting>{m.nav_waiting()}</Waiting>}
        </span>
        {standing === "blocked" ? (
          <Button
            variant="outline"
            className="max-md:h-11"
            disabled={set.isPending}
            onClick={() => change(Access.UNSPECIFIED)}
          >
            {m.group_unblock()}
          </Button>
        ) : (
          <Choose<Chosen>
            label={label}
            value={asked ? "blocked" : chosen[here.access]}
            choices={[
              ["allowed", m.group_receive()],
              ["muted", m.group_mute()],
              ["blocked", m.contact_block()],
            ]}
            disabled={set.isPending}
            choose={(to) => {
              if (to === "blocked") setAsked(true)
              else if (accesses[to] === here.access) setAsked(false)
              else change(accesses[to])
            }}
          />
        )}
      </div>
      {asked && standing !== "blocked" ? (
        <Ask
          yes={m.contact_block()}
          busy={set.isPending}
          go={() => change(Access.BLOCKED)}
          close={() => setAsked(false)}
        >
          {m.group_block_ask({ name })}
        </Ask>
      ) : (
        <output className="remark text-pretty text-muted-foreground">{now({ name })}</output>
      )}
      {set.error && <Why reason={{ text: m.models_failed() }} />}
    </div>
  )
}
