import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { type ReactNode, useEffect, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type Group,
  GroupAccess as Access,
  type GroupAgent,
  type GroupPerson,
} from "@rpc/letterati/v1/groups_pb"

import { Composer } from "@/composer"
import { Conversation, Trouble } from "@/conversation"
import { Doing, Waits } from "@/doing"
import { Sign } from "@/groups"
import { standingOf, useAgents } from "@/lib/agents"
import { groupName, partOf, standingIn, useGroup, useGroupAccess, whisperTo } from "@/lib/groups"
import { platformName } from "@/lib/im"
import type { Person } from "@/lib/mention"
import { opens } from "@/lib/presence"
import { say } from "@/lib/talk"
import { Missing } from "@/missing"
import { Why } from "@/models"
import { Note } from "@/note"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { Return, since } from "@/pausing"
import { Present } from "@/present"
import { doingOf, here as asPerson } from "@/room"
import { Button, buttonVariants } from "@/ui/button"

/** A group on a messaging platform, seen from one of the agents that were brought into
 * it. */
export function GroupPage({ agent, id }: { agent: Agent; id: string }) {
  const agents = useAgents()
  const { group, people, failed, again } = useGroup(id)
  if (failed) return <ReadFailed className="p-6" again={again} />
  if (group === undefined || !agents) return null
  const here = group?.agents.find((a) => a.agentId === agent.id)
  if (!group || !here) return <Missing />
  return <GroupTalk agent={agent} here={here} group={group} people={people} agents={agents} />
}

function GroupTalk({
  agent,
  here,
  group,
  people,
  agents,
}: {
  agent: Agent
  /** The same one, as it stands there. */
  here: GroupAgent
  group: Group
  people: GroupPerson[]
  agents: Agent[]
}) {
  const { id, recipientId } = group
  const name = groupName(group)
  // Whoever has only just spoken is not known yet. They are no agent either.
  const who = (of: string): Person =>
    agents.find((a) => a.id === of) ?? {
      id: of,
      name: people.find((p) => p.id === of)?.name ?? "",
      external: true,
    }
  const part = partOf(group)
  const members = part.flatMap((a) => a.member ?? [])
  // In the order they have everywhere, whoever was brought in first.
  const near = agents.filter((a) => part.some((p) => p.agentId === a.id)).map(asPerson)
  const several = near.length > 1
  const speaksTo =
    near.find((p) => p.id === recipientId) ?? near.find((p) => p.id === agent.id) ?? near[0]
  // The agents there are told whether the user looks on.
  useEffect(() => {
    opens(id)
    return () => opens(undefined)
  }, [id])

  const working = members.find((p) => p.workingSince)
  // The light goes out where it was.
  const [last, setLast] = useState(working?.agentId)
  if (working && working.agentId !== last) setLast(working.agentId)
  const standing = standingIn(here)
  const takesPart = standing === "allowed" && !agent.dormantSince
  const lit = working?.agentId ?? last
  const present = lit !== undefined ? who(lit) : takesPart ? speaksTo : undefined

  const stuck = members.flatMap(({ agentId, problem, workingSince }) =>
    problem && !workingSince
      ? [{ id: agentId, name: several ? who(agentId).name : undefined, problem }]
      : [],
  )
  const next = here.nextAt && timestampMs(here.nextAt)
  let line: ReactNode = null
  if (working)
    line = (
      <Doing room={id} since={working.workingSince}>
        {doingOf(who(working.agentId), working)}
      </Doing>
    )
  else if (takesPart && next && !here.member?.problem)
    line = <Waits key={next} room={id} at={next} />
  const leaving = standingOf(agent) === "leaving"
  const writes = takesPart && !leaving && speaksTo

  return (
    <Conversation
      id={id}
      name={name}
      unread={group.unread}
      draft={writes ? `rooms/${id}` : undefined}
      who={who}
      present={present}
      since={working?.workingSince}
      room
      told
      group={{ several: group.agents.length > 1 }}
      back={{ to: "/agents/$agentId/contacts", params: { agentId: agent.id } }}
      head={
        <>
          <h1 className="-ml-2 min-w-0">
            <Link
              to="/agents/$agentId/groups/$groupId/settings"
              params={{ agentId: agent.id, groupId: id }}
              aria-label={m.group_about({ name })}
              className={cn(
                buttonVariants({ variant: "ghost" }),
                "h-10 max-w-full justify-start gap-2.5 px-2 max-md:h-11",
              )}
            >
              <Sign large />
              <span className="ui-strong truncate">{name}</span>
            </Link>
          </h1>
          <span className="label min-w-0 flex-1 truncate text-muted-foreground">
            {platformName(group.platform)}
          </span>
          <Present room={{ members }} people={near} />
        </>
      }
      trouble={takesPart && <Trouble of={stuck} />}
    >
      {writes ? (
        <Composer
          draft={`rooms/${id}`}
          near={[id]}
          called={who}
          name={speaksTo.name}
          people={near}
          recipient={speaksTo.id}
          speakTo={(one) => whisperTo(id, one)}
          whispers
          hue={working && present?.hue}
          working={!!working}
          placeholder={m.contact_whisper({ name: speaksTo.name })}
          above={line}
          // It says whose it is, though it be the one it is for anyway: that could have
          // become another one meanwhile, who is not to see it.
          send={(text, to, ...what) => say(id, text, to.length > 0 ? to : [speaksTo.id], ...what)}
        />
      ) : (
        !(takesPart && leaving) && (
          <>
            {line && <div className="mb-3">{line}</div>}
            <Outside agent={agent} here={here} group={group} />
          </>
        )
      )}
    </Conversation>
  )
}

/** Why an agent takes no part in a group, and what can be done about it. */
function Outside({ agent, here, group }: { agent: Agent; here: GroupAgent; group: Group }) {
  const { name } = agent
  const [asked, setAsked] = useState(false)
  const set = useGroupAccess(group.id, agent.id)
  const standing = standingIn(here)
  const to = (access: Access) => () => set.mutate(access, { onSuccess: () => setAsked(false) })
  const why = set.error && <Why reason={{ text: m.models_failed() }} />
  const button = (text: string, act: () => void) => (
    <Button variant="outline" className="max-md:h-11" disabled={set.isPending} onClick={act}>
      {text}
    </Button>
  )

  if (agent.dormantSince)
    return (
      <Note text={since(agent)}>
        <Return agent={agent} />
      </Note>
    )
  switch (standing) {
    case "blocked":
      return (
        <Note text={m.group_is_blocked({ name })}>
          {why}
          {button(m.group_unblock(), to(Access.UNSPECIFIED))}
        </Note>
      )
    case "left":
      return <Note text={m.group_is_left({ name })} />
    case "muted":
      return (
        <Note text={m.group_is_muted({ name })}>
          {why}
          {button(m.group_unmute(), to(Access.ALLOWED))}
        </Note>
      )
    case "undecided":
      return (
        <Note asks={asked} text={asked ? m.group_block_ask({ name }) : invitation(here, name)}>
          {why}
          <span className="flex gap-2">
            {!asked && (
              <Button className="max-md:h-11" disabled={set.isPending} onClick={to(Access.ALLOWED)}>
                {m.group_allow()}
              </Button>
            )}
            {/* It stays the same button, so that it keeps the focus. */}
            <Button
              key="block"
              variant={asked ? "default" : "outline"}
              className="max-md:h-11"
              disabled={set.isPending}
              onClick={asked ? to(Access.BLOCKED) : () => setAsked(true)}
            >
              {m.contact_block()}
            </Button>
            {asked && (
              <Button
                variant="ghost"
                className="max-md:h-11"
                disabled={set.isPending}
                onClick={() => setAsked(false)}
              >
                {m.im_leave()}
              </Button>
            )}
          </span>
        </Note>
      )
    default:
      return null
  }
}

/** Who brought the agent in, and what allowing it does. */
function invitation({ invitedByUser, inviter }: GroupAgent, name: string) {
  if (invitedByUser) return m.group_ask_you({ name })
  return inviter ? m.group_ask_other({ name, inviter }) : m.group_ask({ name })
}
