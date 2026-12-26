import type { Agent } from "@rpc/letterati/v1/agents_pb"

/** What stands for an agent in the address of its pages. */
export const addressOf = ({ id, handle }: Pick<Agent, "id" | "handle">) => handle || id

/** Whom an address has led to on this page: one that is open stays with its agent when
 * that gets another handle. Opened anew, the address of an old handle leads nowhere. */
const led = new Map<string, string>()

/** The agent at an address: its id, which always leads to it, or its handle. */
export function agentAt<A extends Pick<Agent, "id" | "handle">>(all: A[], address: string) {
  const typed = address.toLowerCase()
  const found = all.find(({ id, handle }) => typed === id || (handle && typed === handle))
  if (found) led.set(address, found.id)
  return found ?? all.find(({ id }) => id === led.get(address))
}
