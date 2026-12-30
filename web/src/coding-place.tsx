import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { Folder } from "lucide-react"
import { type ReactNode, useState } from "react"

import { Menu } from "@/coding-menu"
import { Steps } from "@/coding-steps"
import { Directory } from "@/directory"
import { choices, lacks, lookAgain, offered, standingOf, useStandings, vendors } from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { last } from "@/lib/path"
import { plain } from "@/lib/plain"
import { api, isAsleep, refusal, useAct, useSpaces } from "@/lib/spaces"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import type { CodingStanding } from "@rpc/letterati/v1/coding_agents_pb"
import type { RoomPlace } from "@rpc/letterati/v1/rooms_pb"
import { type Space, SpaceState } from "@rpc/letterati/v1/spaces_pb"
import { Button, buttonVariants } from "@/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** Whether one can work there, if only after it has started. */
export const isThere = (space: Space) => space.state === SpaceState.CONNECTED || isAsleep(space)

/** Where a coding agent is to work, and how it stands there. Where the room says it,
 * that is `fixed`, and there is nothing to choose. `alone` is for a place that is chosen
 * without a coding agent. */
export function usePlace(
  vendor: string | undefined,
  { fixed, alone = false }: { fixed?: RoomPlace; alone?: boolean } = {},
) {
  const { data, error } = useSpaces()
  const { spaceId, directories, settings } = choices.use()
  const all = data && offered(data.spaces)
  const spaces = fixed ? all?.filter((s) => s.id === fixed.spaceId) : all
  const there = spaces?.filter(isThere)
  // Where there is only one, nobody has to choose.
  const space = there?.find((s) => s.id === spaceId) ?? (there?.length === 1 ? there[0] : undefined)
  // It is not started for a page that is only looked at.
  const asleep = !!space && isAsleep(space)
  const looked = useStandings(space?.id ?? "", (alone || !!vendor) && !!space && !asleep)
  const standing =
    vendor && !asleep ? standingOf(looked.data?.standings, vendors[vendor]!.vendor) : undefined
  return {
    spaces,
    failed: !!error && !data,
    space,
    asleep,
    looked,
    standing,
    ready: alone
      ? !!space && !asleep
      : !!standing && standing.installed && standing.signedIn && !standing.failure,
    fixed,
    directory:
      fixed?.directory ?? ((space && (directories[space.id] ?? looked.data?.recent[0])) || ""),
    settings: vendor ? settings[vendor] : undefined,
  }
}

export type CodingPlace = ReturnType<typeof usePlace>

/** Where it works, at the foot of the box one writes in. It opens to choose the
 * machine and the directory on it, or to say what is still to be done there. */
export function Place({
  who,
  place: { spaces, failed, space, asleep, looked, standing, ready, fixed, directory },
  wrong,
  changed,
  open,
  setOpen,
}: {
  /** Left out where it is chosen without a coding agent. */
  who?: Person
  place: CodingPlace
  /** Why it cannot be this directory. */
  wrong?: string
  /** Something else was chosen. */
  changed(): void
  open: boolean
  setOpen(open: boolean): void
}) {
  if (!spaces && !failed) return null
  // Only what is still to be done on that machine is worth opening.
  if (fixed && (!space || ready))
    return (
      <span
        title={plain(fixed.directory)}
        className="ui flex h-8 min-w-0 items-center gap-1.5 px-2 text-muted-foreground max-md:h-11 pointer-coarse:h-11"
      >
        <Folder className="size-4 shrink-0" />
        <span className="truncate">{plain(last(fixed.directory))}</span>
        <span className="shrink-0 truncate max-md:hidden">{fixed.spaceName}</span>
      </span>
    )
  const none = !spaces?.some(isThere)
  const others = (looked.data?.recent ?? []).filter((path) => path !== directory)
  const go = (path: string) => {
    changed()
    choices.change((now) => ({
      ...now,
      directories: { ...now.directories, [space!.id]: path },
    }))
  }
  return (
    <Menu
      // The steps are to be seen as a whole, and on a phone they take more lines.
      below={ready || innerWidth >= 768 ? 200 : 360}
      gives
      open={open}
      onOpenChange={setOpen}
      label={m.coding_place()}
      // The steps are to stand in few lines.
      className={!space || ready ? "w-100" : "w-140"}
      shows={
        <>
          <Folder className="size-4 text-muted-foreground" />
          <span className="truncate">
            {!space
              ? m.coding_space()
              : !ready
                ? space.place!.name
                : directory.trim()
                  ? plain(last(directory.trim()))
                  : m.coding_directory()}
          </span>
          {space && ready && (
            <span className="shrink-0 text-muted-foreground max-md:hidden">
              {space.place!.name}
            </span>
          )}
        </>
      }
    >
      {/* Not the menu itself: what scrolls and has a ground of its own makes
          Chrome leave a hole in the light behind, as high above as it is below. */}
      <div className="min-h-0 overflow-y-auto">
        <div className="grid grid-cols-[minmax(0,1fr)] gap-4 p-3">
          {failed && <Why reason={{ text: m.spaces_failed() }} />}
          {spaces?.length === 0 && (
            <Nowhere text={m.coding_no_space()}>{m.coding_connect_space()}</Nowhere>
          )}
          {/* Where there is only one, there is nothing to choose. */}
          {spaces && (spaces.length > 1 || (spaces.length === 1 && !space)) && (
            <div className="grid grid-cols-[minmax(0,1fr)] gap-1.5">
              <span id="space" className="label">
                {m.coding_space()}
              </span>
              <ToggleGroup
                aria-labelledby="space"
                variant="outline"
                className="w-full flex-wrap"
                value={space ? [space.id] : []}
                // Pressing the chosen one again would leave none.
                onValueChange={([next]) => {
                  if (!next) return
                  changed()
                  choices.change((now) => ({ ...now, spaceId: next }))
                }}
              >
                {spaces.map((s) => (
                  <ToggleGroupItem
                    key={s.id}
                    value={s.id}
                    disabled={!isThere(s)}
                    className="max-w-full max-md:h-11"
                  >
                    <span className="truncate">{s.place!.name}</span>
                    {s.state !== SpaceState.CONNECTED && (
                      <span className="label">
                        ·{" "}
                        {s.state === SpaceState.STOPPED
                          ? m.coding_is_stopped()
                          : s.state === SpaceState.STARTING
                            ? m.coding_is_starting()
                            : m.coding_not_connected()}
                      </span>
                    )}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </div>
          )}
          {!!spaces?.length && none && (
            <Nowhere text={m.coding_none_connected()}>{m.coding_see_spaces()}</Nowhere>
          )}
          {space && asleep && <Asleep space={space} />}
          {who && space && !asleep && !ready && (
            <Standing
              key={`${space.id} ${who.id}`}
              name={who.name}
              space={space.place!.name}
              spaceId={space.id}
              on={space}
              standing={standing}
              error={looked.error}
              looking={looked.isPending}
            />
          )}
          {space && ready && (
            <Directory key={space.id} spaceId={space.id} path={directory} wrong={wrong} set={go} />
          )}
        </div>
        {space && ready && others.length > 0 && (
          <div className="grid grid-cols-[minmax(0,1fr)] border-t py-1">
            <p className="label px-3 pt-1.5 pb-1 text-muted-foreground">{m.coding_recent()}</p>
            {others.map((path) => (
              <button
                key={path}
                type="button"
                className="code min-h-8 px-3 py-1 text-left wrap-anywhere outline-none hover:bg-accent focus-visible:bg-accent max-md:min-h-11"
                onClick={() => {
                  go(path)
                  setOpen(false)
                }}
              >
                {plain(path)}
              </button>
            ))}
          </div>
        )}
      </div>
    </Menu>
  )
}

const Nowhere = ({ text, children }: { text: string; children: ReactNode }) => (
  <div className="grid justify-items-start gap-3">
    <p className="ui text-pretty">{text}</p>
    <Link to="/admin/spaces" className={cn(buttonVariants({ variant: "outline" }), "max-md:h-11")}>
      {children}
    </Link>
  </div>
)

/** A machine that has to start first. */
function Asleep({ space: { id: spaceId, state, place } }: { space: Space }) {
  const start = useAct(() => api.startSpace({ spaceId }))
  const space = place!.name
  if (state === SpaceState.STARTING)
    return <output className="ui text-muted-foreground">{m.coding_starting({ space })}</output>
  return (
    <div className="grid justify-items-start gap-3">
      <p className="ui text-pretty">{m.coding_stopped({ space })}</p>
      {start.error && <Why reason={refusal(start.error)} />}
      <Button
        variant="outline"
        className="max-md:h-11"
        disabled={start.isPending}
        onClick={() => start.mutate()}
      >
        {m.space_start()}
      </Button>
    </div>
  )
}

/** Why one cannot work on a machine yet, and what to do about it. */
function Standing({
  name,
  space,
  spaceId,
  on,
  standing,
  error,
  looking,
}: {
  name: string
  space: string
  spaceId: string
  on: Space
  standing?: CodingStanding
  error: unknown
  looking: boolean
}) {
  const [again, setAgain] = useState(false)
  if (looking)
    return <output className="ui text-muted-foreground">{m.coding_looking({ name, space })}</output>
  async function look() {
    setAgain(true)
    // Should that fail, what was so before is still shown.
    await lookAgain(spaceId).catch(() => {})
    setAgain(false)
  }
  const unclear = !!error || !standing || !!standing.failure
  const button = (
    <Button
      variant="outline"
      className="max-md:h-11"
      disabled={again}
      aria-live="polite"
      onClick={() => void look()}
    >
      {again ? m.coding_looking({ name, space }) : m.coding_look_again()}
    </Button>
  )
  if (unclear)
    return (
      <div className="grid grid-cols-[minmax(0,1fr)] justify-items-start gap-3">
        <Why
          reason={{
            text: m.coding_unclear({ name, space }),
            detail: standing?.failure && plain(standing.failure),
          }}
        />
        {button}
      </div>
    )
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
      <p className="ui-strong text-pretty">{lacks(standing)({ name, space })}</p>
      <Steps standing={standing} spaceId={spaceId} space={space} on={on}>
        {button}
      </Steps>
    </div>
  )
}
