import { createFileRoute } from "@tanstack/react-router"

import { Page } from "@/page"
import { m } from "@/paraglide/messages"
import { Status } from "@/status"

export const Route = createFileRoute("/admin/status")({ component: All })

function All() {
  return (
    <Page title={m.status_title()} back="/admin">
      <Status />
    </Page>
  )
}
