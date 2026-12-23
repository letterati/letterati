import { useEffect, useRef, useState, useSyncExternalStore } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { markRead, useTalk } from "@/lib/talk"

const onVisible = (changed: () => void) => {
  document.addEventListener("visibilitychange", changed)
  return () => document.removeEventListener("visibilitychange", changed)
}

/** Stands where the newest words end, in a box they stand in. Once somebody
 * has that before them, all of it is read. */
export function ReadToHere({ agent }: { agent: Agent }) {
  const end = useRef<HTMLSpanElement>(null)
  const [seen, setSeen] = useState(false)
  const looking = useSyncExternalStore(onVisible, () => document.visibilityState === "visible")
  const last = useTalk(agent.mainConversationId)?.events.at(-1)?.id

  useEffect(() => {
    const watch = new IntersectionObserver((all) => setSeen(all.at(-1)!.isIntersecting))
    watch.observe(end.current!)
    return () => watch.disconnect()
  }, [])
  useEffect(() => {
    if (seen && looking && agent.unread > 0 && last !== undefined) markRead(agent, last)
  }, [seen, looking, agent, last])

  return <span ref={end} aria-hidden className="absolute bottom-0 left-0 size-px" />
}
