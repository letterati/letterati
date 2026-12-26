import { Code, ConnectError } from "@connectrpc/connect"
import { createFileRoute, Link } from "@tanstack/react-router"
import { useEffect, useState } from "react"

import { api } from "@/lib/forwards"
import { m } from "@/paraglide/messages"
import { Button, buttonVariants } from "@/ui/button"
import { Empty, EmptyContent, EmptyHeader, EmptyTitle } from "@/ui/empty"

/** Where the browser comes from a port forward that wants to know who is there. Every
 * page asks to log in first, so whoever gets here has: they go on to where they were,
 * signed in there as well. */
export const Route = createFileRoute("/forward")({
  component: Enter,
  validateSearch: ({ name, path }: Record<string, unknown>): { name: string; path: string } => ({
    // An address may say anything; a name may look like a number.
    name: String(name ?? ""),
    path: typeof path === "string" ? path : "/",
  }),
})

function Enter() {
  const { name, path } = Route.useSearch()
  const [failure, setFailure] = useState<"none" | "failed">()
  useEffect(() => {
    if (failure) return
    const left = new AbortController()
    api
      .enterForward({ name, path }, { signal: left.signal })
      // This page is no place to come back to.
      .then(({ url }) => location.replace(url))
      .catch((error: unknown) => {
        if (left.signal.aborted) return
        setFailure(ConnectError.from(error).code === Code.NotFound ? "none" : "failed")
      })
    return () => left.abort()
  }, [name, path, failure])
  if (!failure) return null
  return (
    <Empty className="h-full">
      <EmptyHeader>
        <EmptyTitle className="ui-strong">
          {failure === "none" ? m.forward_none() : m.models_failed()}
        </EmptyTitle>
      </EmptyHeader>
      <EmptyContent>
        {failure === "none" ? (
          <Link to="/" className={buttonVariants({ variant: "outline" })}>
            {m.missing_home()}
          </Link>
        ) : (
          <Button variant="outline" onClick={() => setFailure(undefined)}>
            {m.space_retry()}
          </Button>
        )}
      </EmptyContent>
    </Empty>
  )
}
