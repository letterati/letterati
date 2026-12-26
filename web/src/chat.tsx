import { Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { Composer } from "@/composer"
import { Conversation, Replaced, Trouble } from "@/conversation"
import { Doing } from "@/doing"
import { standingOf } from "@/lib/agents"
import { say } from "@/lib/talk"
import { Note } from "@/note"
import { m } from "@/paraglide/messages"
import { Return, since } from "@/pausing"
import { doingOf } from "@/room"

/** The conversation with an agent, once the first words are said. */
export function Chat({ agent }: { agent: Agent }) {
  const { mainConversationId: id, name, hue, problem, standIn, workingSince } = agent
  // It hears nothing more, so there is nowhere to write.
  const leaving = standingOf(agent) === "leaving"
  return (
    <Conversation
      id={id}
      name={name}
      unread={agent.unread}
      who={() => agent}
      present={agent}
      since={workingSince}
      place={agent.workingIn}
      searching={agent.searching}
      farewell={leaving}
      told={!leaving}
      head={
        <Link
          to="/agents/$agentId/profile"
          params={{ agentId: agent.id }}
          aria-label={m.agent_page({ name })}
          className="-mx-1.5 flex h-11 min-w-0 items-center gap-2.5 px-1.5 outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
        >
          <Seal name={name} hue={hue} size={30} />
          <h1 className="ui-strong truncate">{name}</h1>
        </Link>
      }
      trouble={
        problem ? (
          !workingSince && <Trouble of={[{ id: agent.id, problem }]} />
        ) : (
          <Replaced of={standIn && !agent.dormantSince ? [{ id: agent.id, standIn }] : []} />
        )
      }
    >
      {agent.dormantSince ? (
        <Note text={since(agent)}>
          <Return agent={agent} />
        </Note>
      ) : leaving ? null : (
        <Composer
          draft={id}
          near={[id]}
          name={name}
          hue={hue}
          working={!!workingSince}
          above={
            workingSince && (
              <Doing room={id} since={workingSince}>
                {doingOf(agent, agent)}
              </Doing>
            )
          }
          placeholder={workingSince ? m.chat_say_more() : m.chat_say({ name })}
          send={(text, to, files) => say(id, text, to, files)}
        />
      )}
    </Conversation>
  )
}
