import { Ellipsis, ExternalLink } from "lucide-react"
import { type RefObject, useEffect, useEffectEvent } from "react"

import { usedWithin } from "@/lib/presence"
import { isToggle, told, type Told } from "@/lib/terminal-page"
import { m } from "@/paraglide/messages"
import { FontSize } from "@/terminal-parts"
import { Button, buttonVariants } from "@/ui/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from "@/ui/dropdown-menu"

/** The page of a terminal, in a frame. */
export function TerminalFrame({
  frame,
  src,
  title,
  hear,
}: {
  frame: RefObject<HTMLIFrameElement | null>
  src: string
  title: string
  /** What it tells. */
  hear(said: Told): void
}) {
  const heard = useEffectEvent(({ source, origin, data }: MessageEvent) => {
    if (origin !== location.origin || !source || source !== frame.current?.contentWindow) return
    const said = told(data)
    if (!said) return
    if (said.used) usedWithin()
    hear(said)
  })
  useEffect(() => {
    window.addEventListener("message", heard)
    return () => window.removeEventListener("message", heard)
  }, [])
  return (
    // oxlint-disable-next-line react/iframe-missing-sandbox -- a page of Letterati's own
    <iframe
      ref={frame}
      src={src}
      title={title}
      className="block min-h-0 w-full flex-1 border-0 in-data-drawn:pointer-events-none"
    />
  )
}

const small = "text-muted-foreground max-md:size-11 pointer-coarse:size-11"

/** What there is to do with the one that is shown: the size of its text, and a tab of its
 * own, which takes it over. */
export const FrameTools = ({
  frame,
  tab,
}: {
  frame: RefObject<HTMLIFrameElement | null>
  /** The address for that. */
  tab: string
}) => (
  <>
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button variant="ghost" size="icon-sm" aria-label={m.terminal_more()} className={small} />
        }
      >
        <Ellipsis />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-52">
        <FontSize
          zoom={(by) => frame.current?.contentWindow?.postMessage({ zoom: by }, location.origin)}
        />
      </DropdownMenuContent>
    </DropdownMenu>
    <a
      href={tab}
      target="_blank"
      rel="noopener"
      aria-label={m.terminal_in_tab()}
      title={m.terminal_in_tab()}
      className={buttonVariants({ variant: "ghost", size: "icon-sm", className: small })}
    >
      <ExternalLink />
    </a>
  </>
)

/** Has the keys for it open and shut the terminals. A shell does not use them. */
export function useToggle(on: boolean, toggle: () => void) {
  const pressed = useEffectEvent((event: globalThis.KeyboardEvent) => {
    if (!isToggle(event)) return
    event.preventDefault()
    toggle()
  })
  useEffect(() => {
    if (!on) return
    window.addEventListener("keydown", pressed)
    return () => window.removeEventListener("keydown", pressed)
  }, [on])
}
