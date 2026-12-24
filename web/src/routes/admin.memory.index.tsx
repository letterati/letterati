import { createFileRoute } from "@tanstack/react-router"

import { AdminAgents } from "@/admin-agents"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/memory/")({
  component: () => <AdminAgents title={m.memory_title()} to="/admin/memory/$agentId" />,
})
