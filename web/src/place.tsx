import { Link } from "@tanstack/react-router"

import { sought } from "@/lib/reply"
import { m } from "@/paraglide/messages"

/** One of an agent's conversations other than its main one. */
export interface Place {
  /** What a room is about, or what the external person or the group is called. */
  topic: string
  private: boolean
  group: boolean
}

/** What it is called where several kinds of them stand together. */
export function placeName({ topic, private: alone, group }: Place) {
  if (alone) return m.private_with({ name: topic })
  if (group) return topic ? m.group_named({ name: topic }) : m.group_unnamed()
  return topic
}

/** The way there. A private chat and a group belong to the pages of an agent that is
 * there, a room has its own. */
export function PlaceLink({
  agentId,
  id,
  of,
  className,
  onClick,
  children = placeName(of),
}: {
  agentId: string
  id: string
  of: Place
  className: string
  onClick?(): void
  children?: string
}) {
  if (of.private)
    return (
      <Link
        to="/agents/$agentId/contacts/$contactId"
        params={{ agentId, contactId: id }}
        className={className}
        onClick={onClick}
      >
        {children}
      </Link>
    )
  if (of.group)
    return (
      <Link
        to="/agents/$agentId/groups/$groupId"
        params={{ agentId, groupId: id }}
        className={className}
        onClick={onClick}
      >
        {children}
      </Link>
    )
  return (
    <Link to="/rooms/$roomId" params={{ roomId: id }} className={className} onClick={onClick}>
      {children}
    </Link>
  )
}

/** The way to one message, by its event and the conversation it is in: an agent's main one
 * where that is no other place. */
export function MessageLink({
  event,
  of,
  ...to
}: {
  agentId: string
  id: string
  of?: Place
  event: bigint
  className: string
  children: string
}) {
  // The conversation goes there once it is open.
  const seek = () => sought.set({ conversation: to.id, event: String(event) })
  if (of) return <PlaceLink {...to} of={of} onClick={seek} />
  const { agentId, className, children } = to
  return (
    <Link to="/agents/$agentId" params={{ agentId }} className={className} onClick={seek}>
      {children}
    </Link>
  )
}
