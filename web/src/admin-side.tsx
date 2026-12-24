import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import {
  AlarmClock,
  ArrowLeft,
  Box,
  HardDrive,
  MessageCircle,
  NotebookText,
  Server,
  UsersRound,
} from "lucide-react"

import { m } from "@/paraglide/messages"
import { row, SideOf } from "@/side"

const pages = [
  { to: "/admin/agents", icon: UsersRound, name: m.agents_title },
  { to: "/admin/models", icon: Box, name: m.models_title },
  { to: "/admin/memory", icon: NotebookText, name: m.memory_title },
  { to: "/admin/reminders", icon: AlarmClock, name: m.reminders_title },
  { to: "/admin/im", icon: MessageCircle, name: m.im_title },
  { to: "/admin/spaces", icon: HardDrive, name: m.spaces_title },
  { to: "/admin/core", icon: Server, name: m.core_title },
] as const

export const AdminSide = () => (
  <SideOf
    label={m.nav_admin()}
    footer={
      <Link to="/" className={cn(row, "flex-1")}>
        <ArrowLeft className="size-4.25 text-muted-foreground" />
        <span className="truncate">{m.nav_front()}</span>
      </Link>
    }
  >
    <h2 className="label px-2 pb-1.5 text-muted-foreground">{m.nav_admin()}</h2>
    <div className="grid grid-cols-[minmax(0,1fr)] gap-px">
      {pages.map(({ to, icon: Icon, name }) => (
        <Link key={to} to={to} className={row}>
          <Icon className="size-4.25 text-muted-foreground" />
          <span className="truncate">{name()}</span>
        </Link>
      ))}
    </div>
  </SideOf>
)
