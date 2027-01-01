import { Reply } from "lucide-react"
import { useEffect, useLayoutEffect, useRef, useState } from "react"

import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

/** What is selected in the words of one message; nothing where it is in several. */
function selected(page: Element) {
  const selection = getSelection()
  if (!selection || selection.isCollapsed) return undefined
  const range = selection.getRangeAt(0)
  const found = [...page.querySelectorAll<HTMLElement>("[data-event]")].flatMap((message) => {
    const words = range.intersectsNode(message) && message.querySelector(".message")
    if (!words) return []
    // Three presses select up to the beginning of what comes next, and the pointer easily
    // goes as far as the date.
    const all = document.createRange()
    all.selectNodeContents(words)
    const part = range.cloneRange()
    if (part.compareBoundaryPoints(Range.START_TO_START, all) < 0)
      part.setStart(all.startContainer, all.startOffset)
    if (part.compareBoundaryPoints(Range.END_TO_END, all) > 0)
      part.setEnd(all.endContainer, all.endOffset)
    return part.toString().trim() ? { event: message.dataset.event!, part } : []
  })
  return found.length === 1 ? found[0] : undefined
}

/** Offers to reply to what is selected with the mouse in a message, where that ends. It stands
 * beside the messages and not among them, over what they scroll in. */
export function QuoteSelected({
  of,
}: {
  /** What quotes a part of the message of an event, if one can reply to that. */
  of(event: string): ((passage: string) => void) | undefined
}) {
  const own = useRef<HTMLDivElement>(null)
  const [at, setAt] = useState<{ x: number; y: number }>()
  const can = useRef(of)
  useLayoutEffect(() => {
    can.current = of
  })

  useEffect(() => {
    const page = own.current!.parentElement!
    const ended = new AbortController()
    const { signal } = ended
    let pressed = false
    function look() {
      const found = pressed ? undefined : selected(page)
      const end = found && can.current(found.event) && [...found.part.getClientRects()].at(-1)
      const { top, left, width, height } = page.getBoundingClientRect()
      const below = end ? end.bottom - top : -1
      if (!end || below < 0 || end.top - top > height) return setAt(undefined)
      setAt({
        x: Math.min(Math.max(end.right - left, edge), width - edge),
        y: below + tall > height ? end.top - top - tall : below,
      })
    }
    const isOwn = ({ target }: Event) => own.current!.contains(target as Node)
    document.addEventListener("selectionchange", look, { signal })
    page.addEventListener("scroll", look, { signal, capture: true, passive: true })
    window.addEventListener("resize", look, { signal })
    window.addEventListener(
      "pointerdown",
      (event) => {
        if (isOwn(event)) return
        pressed = true
        setAt(undefined)
      },
      { signal, capture: true },
    )
    for (const name of ["pointerup", "pointercancel"] as const)
      window.addEventListener(
        name,
        () => {
          pressed = false
          // A press on what is selected takes that back only after this.
          requestAnimationFrame(look)
        },
        { signal, capture: true },
      )
    return () => ended.abort()
  }, [])

  function take() {
    const found = selected(own.current!.parentElement!)
    const quote = found && can.current(found.event)
    if (!quote) return
    // Only a selection tells where the lines of it end.
    const selection = getSelection()!
    selection.removeAllRanges()
    selection.addRange(found.part)
    const passage = selection.toString()
    selection.removeAllRanges()
    quote(passage)
  }

  return (
    <div ref={own} className="absolute top-0 left-0 z-10 size-0">
      {at && (
        <Button
          variant="outline"
          size="sm"
          className="absolute mt-1 -translate-x-1/2 bg-popover shadow-md dark:bg-popover dark:hover:bg-muted"
          style={{ left: at.x, top: at.y }}
          // What is selected stays so.
          onMouseDown={(event) => event.preventDefault()}
          onClick={take}
        >
          <Reply />
          {m.reply()}
        </Button>
      )}
    </div>
  )
}

/** How near to the side its middle comes, and the height that it needs, in pixels. */
const edge = 48
const tall = 40
