import type { Agent } from "@rpc/letterati/v1/agents_pb"

/** Who an agent is, as far as one can change it. */
export type Self = Pick<Agent, "name" | "handle" | "about" | "userName">

const parts = ["name", "handle", "about", "userName"] as const

/** What is written on the page about an agent: the words, and the version they
 * began from. */
export interface Writing {
  from: Self & Pick<Agent, "version">
  to: Self
  /** The agent has changed the same itself since. */
  clash: boolean
}

export const begin = ({ name, handle, about, userName, version }: Agent): Writing => ({
  from: { name, handle, about, userName, version },
  to: { name, handle, about, userName },
  clash: false,
})

/** Whether one has written something else there than it is. */
export const touched = ({ from, to }: Writing, part: keyof Self) => to[part].trim() !== from[part]

export const changed = (now: Writing) => parts.some((part) => touched(now, part))

/** Whether the agent is not any more what one began from. Its handle has no versions. */
export const isPast = ({ from }: Writing, agent: Agent) =>
  agent.version !== from.version || agent.handle !== from.handle

/** Goes on from what the agent is by now. What one has not touched is as it
 * is there, and what one has stays. */
export function follow(now: Writing, agent: Agent): Writing {
  const next = begin(agent)
  for (const part of parts) {
    if (!touched(now, part) || now.to[part].trim() === agent[part]) continue
    next.to[part] = now.to[part]
    // The handle is only ever changed by the user.
    next.clash ||= part !== "handle" && (now.clash || agent[part] !== now.from[part])
  }
  return next
}
