import { createFileRoute } from "@tanstack/react-router"

import { useCore } from "@/lib/core"
import { Page } from "@/page"
import { m } from "@/paraglide/messages"
import { Providers } from "@/providers"

export const Route = createFileRoute("/admin/providers")({
  component: All,
  // The provider that the page is opened to connect anew.
  validateSearch: ({ change }: Record<string, unknown>): { change?: string } =>
    typeof change === "string" && change ? { change } : {},
})

function All() {
  const { state } = useCore()
  const { change } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <Page title={m.providers_title()} back="/admin">
      {state === "connected" && (
        <Providers
          change={change}
          // Loaded again, the page would open the form once more.
          changed={() => void navigate({ search: {}, replace: true })}
        />
      )}
    </Page>
  )
}
