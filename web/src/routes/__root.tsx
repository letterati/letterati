import { createRootRoute, Link, Outlet, useLocation } from "@tanstack/react-router"
import { cn } from "cn"

import { useCore } from "@/lib/core"
import { Login } from "@/login"
import { m } from "@/paraglide/messages"
import { Side } from "@/side"
import { buttonVariants } from "@/ui/button"
import { Empty, EmptyContent, EmptyHeader, EmptyTitle } from "@/ui/empty"

export const Route = createRootRoute({ component: Shell, notFoundComponent: Missing })

/** On a phone the list is the home page, and every other page covers it. */
function Shell() {
  const home = useLocation({ select: (l) => l.pathname === "/" })
  const { state } = useCore()
  // Until the core has answered, nobody knows which page this is.
  if (state === "connecting") return null
  if (state === "logged-out") return <Login />
  return (
    <div className="grid h-dvh grid-cols-[256px_minmax(0,1fr)] max-md:grid-cols-[minmax(0,1fr)]">
      <div className={cn("min-h-0", !home && "max-md:hidden")}>
        <Side />
      </div>
      <main className={cn("min-h-0 min-w-0 md:border-l", home && "max-md:hidden")}>
        <Outlet />
      </main>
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
