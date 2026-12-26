import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import type { Space } from "@rpc/letterati/v1/spaces_pb"

import { isHere } from "./agents"
import { offered, vendors } from "./coding"
import type { Person } from "./mention"

/** Whether so many may be together with the user, as the core has it. */
export const mayMeet = (agents: number, programs: number) =>
  programs === 0 || (programs === 1 && agents <= 1)

const isProgram = ({ id }: Person) => id in vendors

/** Whether all of them together could come into a room. */
export const mayJoin = ({ members, codingAgent }: Room, those: Person[]) => {
  const programs = those.filter(isProgram).length
  return mayMeet(members.length + those.length - programs, (codingAgent ? 1 : 0) + programs)
}

/** Those who are not in a room and could come into it, each of them alone: the
 * agents that are awake, and the coding agents, by what they are called in this
 * browser, where the user has a Space that one could work in. */
export function comers(room: Room, agents: Agent[], spaces: Space[] = []): Person[] {
  const theirs = offered(spaces)
  const at = room.place?.spaceId
  const works = at ? theirs.some((s) => s.id === at) : theirs.length > 0
  return [
    ...agents.filter((a) => isHere(a) && !room.members.some((p) => p.agentId === a.id)),
    ...(works ? Object.values(vendors) : []),
  ]
    .map((who): Person => ({ ...who, joins: true }))
    .filter((who) => mayJoin(room, [who]))
}
