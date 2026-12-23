import { createRootRoute, Link, Outlet, useLocation } from "@tanstack/react-router"
import { cn } from "cn"

import { useCore } from "@/lib/core"
import { Login } from "@/login"
import { m } from "@/paraglide/messages"
import { Side } from "@/side"
import { buttonVariants } from "@/ui/button"
import { Empty, EmptyContent, EmptyHeader, EmptyTitle } from "@/ui/empty"

export const Route = createRootRoute({ component: Shell, notFoundComponent: Missing })

/** The first letter, and what the agent answers, have the page to themselves.
 * On a phone so has every page: with one agent there is no list to choose
 * from yet. */
function Shell() {
  const home = useLocation({ select: (l) => l.pathname === "/" })
  const { state } = useCore()
  // Until the core has answered, nobody knows which page this is.
  if (state === "connecting") return null
  if (state === "logged-out") return <Login />
  return (
    <div
      className={cn(
        "relative grid h-dvh grid-cols-[minmax(0,1fr)]",
        !home && "md:grid-cols-[256px_minmax(0,1fr)]",
      )}
    >
      {!home && (
        <div className="min-h-0 max-md:hidden">
          <Side />
        </div>
      )}
      <main className={cn("min-h-0 min-w-0", !home && "md:border-l")}>
        <Outlet />
      </main>
      {state === "lost" && (
        <output
          className={cn(
            "label absolute bottom-3 left-1/2 z-20 -translate-x-1/2 border bg-card px-3 py-1.5 text-stuck",
            !home && "md:hidden",
          )}
        >
          {m.core_lost()}
        </output>
      )}
    </div>
  )
}

function Missing() {
  return (
    <Empty className="h-full">
      <EmptyHeader>
        <EmptyTitle className="ui-strong">{m.missing_title()}</EmptyTitle>
      </EmptyHeader>
      <EmptyContent>
        <Link to="/" className={buttonVariants({ variant: "outline" })}>
          {m.missing_home()}
        </Link>
      </EmptyContent>
    </Empty>
  )
}
