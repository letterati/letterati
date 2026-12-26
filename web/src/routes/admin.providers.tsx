import { createFileRoute } from "@tanstack/react-router"

import { useCore } from "@/lib/core"
import { Page } from "@/page"
import { m } from "@/paraglide/messages"
import { Providers } from "@/providers"

export const Route = createFileRoute("/admin/providers")({ component: All })

function All() {
  const { state } = useCore()
  return (
    <Page title={m.providers_title()} back="/admin">
      {state === "connected" && <Providers />}
    </Page>
  )
}
