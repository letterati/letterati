import { useEffect, useRef, useState, useSyncExternalStore } from "react"

import { shows } from "@/lib/presence"
import { markRead, useTalk } from "@/lib/talk"

const onVisible = (changed: () => void) => {
  document.addEventListener("visibilitychange", changed)
  return () => document.removeEventListener("visibilitychange", changed)
}

/** Stands where the newest words end, in a box they stand in. Once somebody
 * has that before them, all of it is read. */
export function ReadToHere({ id, unread }: { id: string; unread: number }) {
  const end = useRef<HTMLSpanElement>(null)
  const [seen, setSeen] = useState(false)
  const looking = useSyncExternalStore(onVisible, () => document.visibilityState === "visible")
  const last = useTalk(id)?.events.at(-1)?.id

  useEffect(() => {
    const watch = new IntersectionObserver((all) => setSeen(all.at(-1)!.isIntersecting))
    watch.observe(end.current!)
    return () => watch.disconnect()
  }, [])
  useEffect(() => {
    if (seen && looking && unread > 0 && last !== undefined) markRead(id, last)
  }, [seen, looking, id, unread, last])

  useEffect(() => {
    if (!seen) return
    shows(id)
    return () => shows(undefined)
  }, [seen, id])

  return <span ref={end} aria-hidden className="absolute bottom-0 left-0 size-px" />
}
