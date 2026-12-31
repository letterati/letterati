import { Seal } from "@letterati/react"
import { cn } from "cn"
import { MessageCircle } from "lucide-react"

import { personOf } from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { portraitOf } from "@/lib/portrait"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"

/** An agent as one of those the user can speak to. */
export const here = (agent: Person & Partial<Pick<Agent, "dormantSince">>): Person => ({
  ...agent,
  away: !!agent.dormantSince,
})

/** Everybody in a room but the user, the agents in the order they have everywhere. */
export const faces = ({ members, codingAgent }: Room, agents: Agent[]): Person[] => [
  ...agents.filter((a) => members.some((p) => p.agentId === a.id)).map(here),
  ...(codingAgent ? [{ ...personOf(codingAgent), away: !codingAgent.spaceId }] : []),
]

/** Those who are there, one over the other, as a portrait of the room. */
export function Faces({ of, className }: { of: Person[]; className?: string }) {
  const [one, two] = of
  if (!one)
    return <MessageCircle className={cn("size-6 p-0.75 text-muted-foreground", className)} />
  if (!two) return <Seal {...portraitOf(one)} size={24} className={className} />
  return (
    <span className={cn("relative block size-6 shrink-0", className)}>
      <Seal {...portraitOf(one)} size={17} className="absolute! top-0 left-0" />
      <Seal {...portraitOf(two)} size={17} className="absolute! right-0 bottom-0" />
    </span>
  )
}
