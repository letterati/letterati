import type { Work } from "./coding"

/** Who comes into a room with a message: they are there and it is said, or neither. */
export interface Joining {
  /** By their ids. */
  agents: string[]
  /** A coding agent, with the id it is to have. */
  coding?: Work & { id: string }
}

/** What this browser kept of it, as far as it is still valid. */
export function joiningOf(kept: unknown): Joining | undefined {
  const { agents, coding } = (kept ?? {}) as Partial<Joining>
  if (!Array.isArray(agents)) return undefined
  const valid =
    typeof coding?.id === "string" &&
    typeof coding.spaceId === "string" &&
    typeof coding.directory === "string" &&
    typeof coding.vendor === "number" &&
    typeof coding.settings?.model === "string" &&
    typeof coding.settings.effort === "string"
  return {
    agents: agents.filter((id) => typeof id === "string"),
    coding: valid ? coding : undefined,
  }
}
