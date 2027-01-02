import { cn } from "cn"
import { Plus } from "lucide-react"

import { m } from "@/paraglide/messages"
import type { Room } from "@rpc/letterati/v1/rooms_pb"

/** A row of a side. */
export const row =
  "ui relative flex h-8.5 min-w-0 items-center gap-2.5 px-2 outline-none hover:bg-foreground/5 focus-visible:ring-2 focus-visible:ring-ring aria-[current=page]:bg-sidebar-accent max-md:h-11.5 pointer-coarse:h-11.5"

/** What stands before a row that begins something new. */
export const New = () => (
  <span className="grid size-6 shrink-0 place-items-center rounded-full border border-dashed border-input text-muted-foreground">
    <Plus className="size-4.25" />
  </span>
)

const none: ReadonlySet<string> = new Set()

/** How it stands with a room, for the list. `asked` are the conversations where something
 * waits for the user to enter it; in an archived one nothing does. */
export function standing(
  { id, members, codingAgent: coding, underWay, unread }: Room,
  asked = none,
) {
  return {
    asks: asked.has(id),
    working: members.some((p) => p.workingSince) || !!(underWay?.turns || underWay?.subagents),
    waiting: !!coding?.requests.length,
    background: underWay?.backgroundCommands,
    stuck: members.some((p) => p.problem) || !!coding?.problem,
    unread,
  }
}

/** How it stands with something that people are at. What waits for the user counts for
 * more than what is being done, and that for more than what does not go on. */
export function State({
  working,
  waiting = false,
  asks = false,
  background = 0,
  stuck,
  unread,
  className,
}: {
  working: boolean
  /** For the user to decide something. */
  waiting?: boolean
  /** For the user to enter something. */
  asks?: boolean
  /** How many commands go on that nobody waits for. */
  background?: number
  stuck: boolean
  unread: number
  className?: string
}) {
  const waits = waiting ? m.nav_waiting() : asks && m.nav_to_enter()
  if (!waits && !working && !background && !stuck && unread === 0) return null
  return (
    <span className={cn("flex shrink-0 items-center gap-2.5", className)}>
      {waits ? (
        <span className="caption bg-waiting px-1.5 py-0.5 text-on-waiting">{waits}</span>
      ) : working ? (
        <Working />
      ) : stuck ? (
        <span className="caption text-stuck">{m.nav_stuck()}</span>
      ) : (
        background > 0 && (
          // A server for development may run for days, so it keeps still and has no light.
          <span className="mr-1 size-2 rounded-full border-[1.5px] border-muted-foreground/60">
            <span className="sr-only">{m.nav_background({ count: background })}</span>
          </span>
        )
      )}
      <Unread count={unread} />
    </span>
  )
}

/** A small light, which moves while somebody is at work. */
const Working = () => (
  <span className="mr-1 size-2 animate-pulse rounded-full bg-working motion-reduce:animate-none">
    <span className="sr-only">{m.nav_working()}</span>
  </span>
)

/** How much was said that the user has not read, if anything. */
export const Unread = ({ count }: { count: number }) => (
  <Count count={count} label={m.nav_unread({ count })} />
)

/** How many wait for the user, if any. */
export const Count = ({ count, label }: { count: number; label: string }) =>
  count > 0 && (
    <span className="caption min-w-4.5 shrink-0 rounded-full bg-primary px-1 py-px text-center font-semibold text-primary-foreground tabular-nums">
      <span aria-hidden>{count}</span>
      <span className="sr-only">{label}</span>
    </span>
  )
