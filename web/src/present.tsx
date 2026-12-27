import { Popover } from "@base-ui/react/popover"
import { Seal } from "@letterati/react"
import { cn } from "cn"
import { type PointerEvent, useRef, useState } from "react"

import type { Nudges } from "@/conversation"
import { usePhone } from "@/lib/look"
import type { Person } from "@/lib/mention"
import { portraitOf } from "@/lib/portrait"
import { useNudge } from "@/nudge"
import { m } from "@/paraglide/messages"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { Button } from "@/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/ui/tooltip"

/** Those who are in a room, side by side, each with how much it has not seen. One
 * alone is not worth a portrait: the user speaks to nobody else. */
export function Present({
  room,
  people,
  nudge,
}: {
  /** Of a group it is not known what they have not seen. */
  room: Pick<Room, "members" | "codingAgent"> & Partial<Pick<Room, "unseen">>
  people: Person[]
  nudge?: Nudges
}) {
  const most = usePhone() ? 3 : 5
  if (people.length < 2) return null
  const shown = people.length > most ? people.slice(0, most - 1) : people
  const others = people.slice(shown.length)
  const { members, codingAgent: coding, unseen } = room
  const face = (who: Person, named = false) => (
    <Face
      key={who.id}
      who={who}
      named={named}
      coding={who.id === coding?.id}
      works={
        who.id === coding?.id
          ? // Where it waits for the user, it is not at work.
            !!coding.turn && coding.requests.length === 0 && !coding.away
          : members.some((p) => p.agentId === who.id && !!p.workingSince)
      }
      unseen={unseen && (unseen[who.id] ?? 0)}
      nudge={nudge?.near.includes(who.id) ? () => nudge.nudge(who.id) : undefined}
    />
  )
  return (
    <ul aria-label={m.room_members()} className="flex shrink-0 items-center">
      {shown.map((who) => (
        <li key={who.id}>{face(who)}</li>
      ))}
      {others.length > 0 && (
        <li>
          <Popover.Root>
            <Popover.Trigger
              render={
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={m.room_more_members({ count: others.length })}
                  className="caption tabular-nums max-md:size-11 pointer-coarse:size-11"
                />
              }
            >
              +{others.length}
            </Popover.Trigger>
            <Popover.Portal>
              <Popover.Positioner
                side="bottom"
                align="end"
                sideOffset={6}
                collisionPadding={12}
                className="z-50"
              >
                <Popover.Popup
                  aria-label={m.room_other_members()}
                  className="flex max-h-(--available-height) max-w-74 flex-wrap gap-1 overflow-y-auto border bg-popover p-2 text-popover-foreground shadow-md outline-none"
                >
                  {others.map((who) => face(who, true))}
                </Popover.Popup>
              </Popover.Positioner>
            </Popover.Portal>
          </Popover.Root>
        </li>
      )}
    </ul>
  )
}

/** A portrait that tells who it is and how they stand, and by which one nudges
 * them. */
function Face({
  who,
  named,
  coding,
  works,
  unseen,
  nudge,
}: {
  who: Person
  /** With its name below it. */
  named: boolean
  coding: boolean
  works: boolean
  unseen?: number
  /** Left out where it cannot be nudged. */
  nudge?(): Promise<unknown>
}) {
  const [open, setOpen] = useState(false)
  const [failed, setFailed] = useState(false)
  const finger = useRef(false)
  const state = who.away
    ? coding
      ? m.member_gone()
      : m.member_paused()
    : works
      ? m.member_working()
      : unseen === undefined
        ? undefined
        : unseen > 0
          ? m.member_unseen({ count: unseen })
          : m.member_saw_all()
  const count = who.away || works ? 0 : (unseen ?? 0)
  const show = () => {
    setFailed(false)
    setOpen(true)
  }
  const click = useNudge(() => {
    if (!nudge) return show()
    setFailed(false)
    setOpen(false)
    nudge().catch(() => {
      setFailed(true)
      setOpen(true)
    })
  }, show)
  return (
    <Tooltip
      open={open}
      onOpenChange={(opened, { reason }) => {
        // A click has its own meaning here.
        if (reason === "trigger-press") return
        // After a tap the browser says that a mouse came and went, which there is
        // none of. The next tap elsewhere closes it.
        if (reason === "trigger-hover" && finger.current) return
        setOpen(opened)
        if (!opened) setFailed(false)
      }}
    >
      <TooltipTrigger
        closeOnClick={false}
        render={
          <button
            type="button"
            aria-label={
              state
                ? (nudge ? m.member_nudge : m.member_state)({ name: who.name, state })
                : who.name
            }
            // One goes on writing.
            onMouseDown={(e) => e.preventDefault()}
            onPointerDown={(e: PointerEvent) => {
              finger.current = e.pointerType === "touch"
            }}
            onPointerEnter={(e: PointerEvent) => {
              finger.current = e.pointerType === "touch"
            }}
            onClick={click}
            className={cn(
              "flex h-8 min-w-9 cursor-default touch-manipulation items-center justify-center rounded-full outline-none select-none focus-visible:ring-2 focus-visible:ring-ring max-md:h-11 max-md:min-w-10 pointer-coarse:h-11",
              named &&
                "h-auto! w-16 flex-col gap-1 rounded-none pt-2 pb-1.5 focus-visible:ring-inset",
              who.away && "opacity-45",
            )}
          />
        }
      >
        <span className="relative flex">
          <Seal {...portraitOf(who)} size={named ? 32 : 24} />
          {count > 0 && (
            <span
              aria-hidden
              className="absolute -top-1.5 -right-1.5 min-w-4 rounded-full bg-background px-0.75 text-center text-[0.625rem] leading-4 font-medium text-muted-foreground tabular-nums ring-1 ring-border"
            >
              {count > 99 ? "99+" : count}
            </span>
          )}
        </span>
        {named && <span className="caption max-w-full truncate">{who.name}</span>}
      </TooltipTrigger>
      <TooltipContent side="bottom">
        {failed ? (
          <span role="alert">{m.models_failed()}</span>
        ) : (
          <>
            <span className="ui-strong">{who.name}</span>
            {state && <span className="opacity-75">{state}</span>}
          </>
        )}
      </TooltipContent>
    </Tooltip>
  )
}
