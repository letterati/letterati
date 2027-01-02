import { useLocation } from "@tanstack/react-router"
import { cn } from "cn"
import { SquareTerminal } from "lucide-react"

import { touch } from "@/lib/look"
import { isAsleep } from "@/lib/spaces"
import { hrefOfSpace } from "@/lib/terminal-page"
import { m } from "@/paraglide/messages"
import { type Space, SpaceState } from "@rpc/letterati/v1/spaces_pb"
import { buttonVariants } from "@/ui/button"

/** The way to the terminal of a Space, while its machine is there or would start for it. On
 * a phone it opens in place, where going back is one tap, and else in a tab beside this. */
export function TerminalLink({ space }: { space: Space }) {
  const back = useLocation({ select: (l) => l.href })
  if (space.state !== SpaceState.CONNECTED && !isAsleep(space)) return null
  return (
    <a
      href={hrefOfSpace(space.id, { back })}
      {...(!touch && { target: "_blank", rel: "noopener" })}
      className={cn(buttonVariants({ variant: "outline" }), "max-md:h-11")}
    >
      <SquareTerminal />
      {m.terminal()}
    </a>
  )
}
