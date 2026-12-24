import { createFileRoute } from "@tanstack/react-router"

import { AdminAgents } from "@/admin-agents"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/im/")({
  component: () => <AdminAgents title={m.im_title()} to="/admin/im/$agentId" />,
})
