import { Seal } from "@letterati/react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { Composer } from "@/composer"
import { Conversation, Trouble } from "@/conversation"
import { say } from "@/lib/talk"
import { Note } from "@/note"
import { m } from "@/paraglide/messages"
import { Resume, since } from "@/pausing"

/** The conversation with an agent, once the first words are said. */
export function Chat({ agent }: { agent: Agent }) {
  const { mainConversationId: id, name, hue, problem, workingSince } = agent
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
      head={
        <>
          <Seal name={name} hue={hue} size={30} />
          <h1 className="ui-strong min-w-0 flex-1 truncate">{name}</h1>
        </>
      }
      trouble={problem && !workingSince && <Trouble of={[{ id: agent.id, problem }]} />}
    >
      {agent.dormantSince ? (
        <Note text={since(agent)}>
          <Resume agent={agent} />
        </Note>
      ) : (
        <Composer
          draft={id}
          name={name}
          hue={hue}
          working={!!workingSince}
          placeholder={workingSince ? m.chat_say_more() : m.chat_say({ name })}
          send={(text, to, files) => say(id, text, to, files)}
        />
      )}
    </Conversation>
  )
}
