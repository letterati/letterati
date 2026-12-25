import { useNavigate } from "@tanstack/react-router"
import { useEffect } from "react"

import { addressOf, agentAt } from "./address"
import { useAgents } from "./agents"

/** The id of the agent whose page is at an address, or the address itself where there
 * is none. The address becomes that of its handle, when it is not. */
export function useAddressed(address: string) {
  const agents = useAgents()
  const agent = agents && agentAt(agents, address)
  const right = agent ? addressOf(agent) : address
  const navigate = useNavigate()
  useEffect(() => {
    if (right === address) return
    void navigate({
      to: ".",
      params: (now) => ({ ...now, agentId: right }),
      search: true,
      replace: true,
    })
  }, [address, navigate, right])
  return agent?.id ?? address
}
