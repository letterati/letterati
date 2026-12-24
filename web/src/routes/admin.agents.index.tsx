import { createFileRoute } from "@tanstack/react-router"

import { AdminAgents } from "@/admin-agents"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/agents/")({
  component: () => <AdminAgents title={m.agents_title()} to="/admin/agents/$agentId" />,
})
