import { Seal } from "@letterati/react"
import { Link, useLocation } from "@tanstack/react-router"
import { cn } from "cn"
import {
  Activity,
  ArrowLeft,
  Bell,
  Box,
  ChevronRight,
  HardDrive,
  Plug,
  ReceiptText,
} from "lucide-react"
import { type ReactNode, useState } from "react"

import { agentPages } from "@/admin-pages"
import { isParted, useAgents } from "@/lib/agents"
import { toFront } from "@/lib/front"
import { useUnseen } from "@/lib/notices"
import { portraitOf } from "@/lib/portrait"
import { useStatus } from "@/lib/status"
import { m } from "@/paraglide/messages"
import { Away } from "@/pausing"
import { SideOf } from "@/side"
import { Count, row } from "@/side-row"
import type { Agent } from "@rpc/letterati/v1/agents_pb"

/** First what may wait for the user, then each agent with all that is its own, and then
 * what is there for all of them. */
export function AdminSide() {
  return (
    <SideOf
      label={m.nav_admin()}
      title={m.nav_admin()}
      footer={
        <Link {...toFront()} className={cn(row, "flex-1")}>
          <ArrowLeft className="size-4.25 text-muted-foreground" />
          <span className="truncate">{m.nav_front()}</span>
        </Link>
      }
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
        <Rows>
          <Link to="/admin/status" className={row}>
            <Named icon={<Activity />}>{m.status_title()}</Named>
            <Checks />
          </Link>
          <Link to="/admin/notices" className={row}>
            <Named icon={<Bell />}>{m.notices_title()}</Named>
            <Unseen />
          </Link>
        </Rows>
        <Agents />
        <Rows title={m.nav_shared()}>
          <Link to="/admin/providers" className={row}>
            <Named icon={<Plug />}>{m.providers_title()}</Named>
          </Link>
          <Link to="/admin/models" className={row}>
            <Named icon={<Box />}>{m.models_title()}</Named>
          </Link>
          <Link to="/admin/spaces" className={row}>
            <Named icon={<HardDrive />}>{m.spaces_title()}</Named>
          </Link>
          <Link to="/admin/calls" className={row}>
            <Named icon={<ReceiptText />}>{m.calls_title()}</Named>
          </Link>
        </Rows>
      </div>
    </SideOf>
  )
}

/** Those the user has parted from fold into one line behind the others: here one finds
 * them again. */
function Agents() {
  const agents = useAgents()
  // Which agent's pages one is at, and which of them.
  const [, at, page] =
    useLocation({ select: (l) => /^\/admin\/agents\/([^/]+)\/?([^/]*)/.exec(l.pathname) }) ?? []
  const [shown, setShown] = useState(false)
  if (!agents?.length) return null
  const parted = agents.filter(isParted)
  const open = shown || parted.some((a) => a.id === at)
  const rowOf = (agent: Agent) => (
    <OneAgent key={agent.id} agent={agent} chosen={agent.id === at} page={page} />
  )
  return (
    <Rows title={m.agents_title()}>
      {agents.filter((a) => !isParted(a)).map(rowOf)}
      {parted.length > 0 && (
        <button
          type="button"
          aria-expanded={open}
          className={cn(row, "text-left text-muted-foreground")}
          onClick={() => setShown(!open)}
        >
          <span className="grid size-6 shrink-0 place-items-center">
            <ChevronRight className={cn("size-4", open && "rotate-90")} />
          </span>
          <span className="flex-1 truncate">{m.agent_parted()}</span>
          <span className="caption mr-1 tabular-nums">{parted.length}</span>
        </button>
      )}
      {open && parted.map(rowOf)}
    </Rows>
  )
}

/** The one that is chosen has its pages below it. From there one comes to the same page
 * of another. */
function OneAgent({ agent, chosen, page }: { agent: Agent; chosen: boolean; page?: string }) {
  const params = { agentId: agent.id }
  const same = !chosen && agentPages.find(({ to }) => to.endsWith(`/${page}`))
  return (
    <>
      <Link
        to={same ? same.to : "/admin/agents/$agentId"}
        params={params}
        activeOptions={{ exact: true }}
        className={row}
      >
        <Seal {...portraitOf(agent)} size={24} />
        <span className="min-w-0 flex-1 truncate">{agent.name}</span>
        {!isParted(agent) && <Away agent={agent} />}
      </Link>
      {chosen &&
        agentPages.map(({ to, name }) => (
          <Link key={to} to={to} params={params} className={cn(row, "pl-10.5")}>
            <span className="truncate">{name()}</span>
          </Link>
        ))}
    </>
  )
}

/** How many of the checks did not pass. */
function Checks() {
  const count = useStatus().data?.checks.filter((c) => !c.ok).length ?? 0
  return (
    <span className="ml-auto flex">
      <Count count={count} label={m.status_open({ count })} />
    </span>
  )
}

/** That there are notices the user has not seen, and no more: each of them stands on the
 * page. */
const Unseen = () =>
  useUnseen() && (
    <span className="mr-1 ml-auto size-2 shrink-0 rounded-full bg-primary">
      <span className="sr-only">{m.notices_unseen()}</span>
    </span>
  )

const Named = ({ icon, children }: { icon: ReactNode; children: ReactNode }) => (
  <>
    <span className="grid size-6 shrink-0 place-items-center text-muted-foreground *:size-4.25">
      {icon}
    </span>
    <span className="truncate">{children}</span>
  </>
)

const Rows = ({ title, children }: { title?: string; children: ReactNode }) => (
  <section aria-label={title} className="grid grid-cols-[minmax(0,1fr)] gap-px">
    {title && <h2 className="label flex h-8 items-center pl-2 text-muted-foreground">{title}</h2>}
    {children}
  </section>
)
