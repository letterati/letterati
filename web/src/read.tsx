import { type RefObject, useEffect } from "react"

import { attending, onUse } from "@/lib/presence"
import { markRead } from "@/lib/talk"
import { isShown } from "@/lib/unread"

/** How long a page has to stand still before what is on it counts as seen. */
const still = 120
/** How often it looks though nothing moved: something may have lain over it, or the
 * core may not have heard of it. */
const every = 5_000

/** The last message in a box that is on the screen, by its event. Whatever it stands in,
 * `data-news` names it. */
function lastSeen(root: HTMLElement) {
  const screen = window.visualViewport
  const above = screen?.offsetTop ?? 0
  const box = root.getBoundingClientRect()
  const seen = {
    top: Math.max(box.top, above),
    bottom: Math.min(box.bottom, above + (screen?.height ?? window.innerHeight)),
  }
  for (const one of [...root.querySelectorAll<HTMLElement>("[data-news]")].toReversed()) {
    const at = one.getBoundingClientRect()
    if (!isShown(at, seen)) continue
    const middle = (Math.max(at.top, seen.top) + Math.min(at.bottom, seen.bottom)) / 2
    // Something may lie over it, such as a dialog.
    if (one.contains(document.elementFromPoint((at.left + at.right) / 2, middle)))
      return BigInt(one.dataset.news!)
  }
  return undefined
}

/** Has what the user sees in a box count as read, with all that was said before it.
 * They see it while they are at the page, and its window has the focus. */
export function useSeen(root: RefObject<HTMLElement | null>, id: string, unread: number) {
  useEffect(() => {
    if (unread === 0) return
    let timer: ReturnType<typeof setTimeout> | undefined
    function look() {
      timer = undefined
      const last = attending() ? lastSeen(root.current!) : undefined
      if (last !== undefined) markRead(id, last)
    }
    const soon = () => void (timer ??= setTimeout(look, still))
    /** What only goes by is not read. */
    function scrolled() {
      clearTimeout(timer)
      timer = setTimeout(look, still)
    }
    soon()
    const off = onUse(soon)
    const again = setInterval(soon, every)
    const size = new ResizeObserver(soon)
    size.observe(root.current!)
    // The first words of a conversation have place in it without making it any larger.
    const words = new MutationObserver(soon)
    words.observe(root.current!, { childList: true, subtree: true })
    document.addEventListener("scroll", scrolled, { capture: true, passive: true })
    return () => {
      clearTimeout(timer)
      clearInterval(again)
      off()
      size.disconnect()
      words.disconnect()
      document.removeEventListener("scroll", scrolled, { capture: true })
    }
  }, [root, id, unread])
}
