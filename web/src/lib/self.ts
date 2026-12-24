import type { Agent } from "@rpc/letterati/v1/agents_pb"

/** Who an agent is, as far as one can change it. */
export type Self = Pick<Agent, "name" | "about" | "userName">

const parts = ["name", "about", "userName"] as const

/** What is written on the page about an agent: the words, and the version they
 * began from. */
export interface Writing {
  from: Self & Pick<Agent, "version">
  to: Self
  /** The agent has changed the same itself since. */
  clash: boolean
}

export const begin = ({ name, about, userName, version }: Agent): Writing => ({
  from: { name, about, userName, version },
  to: { name, about, userName },
  clash: false,
})

const touched = ({ from, to }: Writing, part: (typeof parts)[number]) =>
  to[part].trim() !== from[part]

export const changed = (now: Writing) => parts.some((part) => touched(now, part))

/** Goes on from another version of the agent. What one has not touched is as it
 * is there, and what one has stays. */
export function follow(now: Writing, agent: Agent): Writing {
  const next = begin(agent)
  for (const part of parts) {
    if (!touched(now, part) || now.to[part].trim() === agent[part]) continue
    next.to[part] = now.to[part]
    next.clash ||= now.clash || agent[part] !== now.from[part]
  }
  return next
}
