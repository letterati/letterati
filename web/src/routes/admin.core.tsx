import { createFileRoute } from "@tanstack/react-router"

import { useCore } from "@/lib/core"
import { when } from "@/lib/when"
import { Card, Line, Page } from "@/page"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/core")({ component: Core })

function Core() {
  const core = useCore()
  const connected = core.state === "connected"
  return (
    <Page title={m.core_title()} back="/admin">
      <Card>
        <Line label={m.core_state()}>
          {connected ? (
            <span className="text-done">{m.core_connected()}</span>
          ) : (
            <span className="text-stuck">{m.core_lost()}</span>
          )}
        </Line>
        {connected && (
          <>
            <Line label={m.core_version()}>
              <span className="code">{core.version}</span>
            </Line>
            <Line label={m.core_migration()}>
              <span className="code">{core.migration}</span>
            </Line>
            <Line label={m.core_since()}>
              <span>{when(core.startedAt)}</span>
            </Line>
          </>
        )}
      </Card>
    </Page>
  )
}
