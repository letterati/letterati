import { createFileRoute } from "@tanstack/react-router"

import { useCore } from "@/lib/core"
import { DefaultModels } from "@/models"
import { Page } from "@/page"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/models")({
  component: Models,
  // Whether the page is opened to choose a model to talk with.
  validateSearch: ({ choose }: Record<string, unknown>): { choose?: true } =>
    choose === true ? { choose } : {},
})

function Models() {
  const { state } = useCore()
  const { choose } = Route.useSearch()
  return (
    <Page title={m.models_title()} back="/admin">
      {state === "connected" && <DefaultModels choose={choose} />}
    </Page>
  )
}
