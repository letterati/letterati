import { createFileRoute } from "@tanstack/react-router"

import { AdminAgents } from "@/admin-agents"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/reminders/")({
  component: () => <AdminAgents title={m.reminders_title()} to="/admin/reminders/$agentId" />,
})
