import { Link } from "@tanstack/react-router"

import { m } from "@/paraglide/messages"
import { buttonVariants } from "@/ui/button"
import { Empty, EmptyContent, EmptyHeader, EmptyTitle } from "@/ui/empty"

export function Missing() {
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
