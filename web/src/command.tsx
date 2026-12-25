import { useEffect, useRef, useState } from "react"

import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

/** Something to take elsewhere as it is: a command for another machine, or a
 * link for another device. */
export function Command({ children: command }: { children: string }) {
  const text = useRef<HTMLElement>(null)
  const [copied, setCopied] = useState(false)

  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(false), 2000)
    return () => clearTimeout(timer)
  }, [copied])

  return (
    <div className="flex items-start gap-2 bg-muted p-1.5 pl-3">
      <code ref={text} className="code min-w-0 flex-1 py-1.5 wrap-anywhere max-md:py-3">
        {command}
      </code>
      <Button
        variant="ghost"
        className="max-md:h-11"
        aria-live="polite"
        onClick={() => void copy(command, text.current!).then(setCopied)}
      >
        {copied ? m.copied() : m.copy()}
      </Button>
    </div>
  )
}

/** Over plain HTTP a browser has no clipboard for a page but this old way,
 * which copies what is selected. If that fails as well, the text is at least
 * selected. */
async function copy(text: string, from: HTMLElement) {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    getSelection()?.selectAllChildren(from)
    return document.execCommand("copy")
  }
}
