import { createFileRoute } from "@tanstack/react-router"

import { useCore } from "@/lib/core"
import { DefaultModels } from "@/models"
import { Page } from "@/page"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/models")({ component: Models })

function Models() {
  const { state } = useCore()
  return (
    <Page title={m.models_title()} back="/admin">
      {state === "connected" && <DefaultModels />}
    </Page>
  )
}
