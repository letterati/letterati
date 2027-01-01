import { m } from "@/paraglide/messages"

/** What there is of each agent besides its own page: where it can be reached, then what
 * one looks into to find out why it said something, and then what it keeps. */
export const agentPages = [
  { to: "/admin/agents/$agentId/im", name: m.im_title },
  { to: "/admin/agents/$agentId/timeline", name: m.timeline_title },
  { to: "/admin/agents/$agentId/contexts", name: m.contexts_title },
  { to: "/admin/agents/$agentId/calls", name: m.calls_title },
  { to: "/admin/agents/$agentId/reminders", name: m.reminders_title },
  { to: "/admin/agents/$agentId/memory", name: m.memory_title },
  { to: "/admin/agents/$agentId/drive", name: m.drive_title },
  { to: "/admin/agents/$agentId/skills", name: m.skills_title },
  { to: "/admin/agents/$agentId/stickers", name: m.stickers_title },
] as const
