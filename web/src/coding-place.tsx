import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { type ReactNode, useState } from "react"

import { Command } from "@/command"
import { Directory } from "@/directory"
import { choices, lookAgain, offered, standingOf, useStandings, vendors } from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { plain } from "@/lib/plain"
import { useSpaces } from "@/lib/spaces"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import type { CodingStanding } from "@rpc/letterati/v1/coding_agents_pb"
import { SpaceState } from "@rpc/letterati/v1/spaces_pb"
import { Button, buttonVariants } from "@/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** Where a coding agent is to work, and how it stands there. */
export function usePlace(vendor: string | undefined) {
  const { data, error } = useSpaces()
  const { spaceId, directories, settings } = choices.use()
  const spaces = data && offered(data.spaces)
  const connected = spaces?.filter((s) => s.state === SpaceState.CONNECTED)
  // Where there is only one, nobody has to choose.
  const space =
    connected?.find((s) => s.id === spaceId) ?? (connected?.length === 1 ? connected[0] : undefined)
  const looked = useStandings(space?.id ?? "", !!vendor && !!space)
  const standing = vendor ? standingOf(looked.data?.standings, vendors[vendor]!.vendor) : undefined
  return {
    spaces,
    failed: !!error && !data,
    space,
    looked,
    standing,
    ready: !!standing && standing.installed && standing.signedIn && !standing.failure,
    directory: (space && (directories[space.id] ?? looked.data?.recent[0])) ?? "",
    settings: vendor ? settings[vendor] : undefined,
  }
}

export type CodingPlace = ReturnType<typeof usePlace>

/** Asks for the machine, then for the directory on it. */
export function Place({
  who,
  place: { spaces, failed, space, looked, standing, ready, directory },
  wrong,
  changed,
}: {
  who: Person
  place: CodingPlace
  /** Why it cannot be this directory. */
  wrong?: string
  /** Something else was chosen. */
  changed(): void
}) {
  if (failed) return <Why reason={{ text: m.spaces_failed() }} />
  if (!spaces) return null
  if (spaces.length === 0)
    return <Nowhere text={m.coding_no_space()}>{m.coding_connect_space()}</Nowhere>
  const none = !spaces.some((s) => s.state === SpaceState.CONNECTED)
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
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
          {spaces.map(({ id, place, state }) => {
            const there = state === SpaceState.CONNECTED
            return (
              <ToggleGroupItem
                key={id}
                value={id}
                disabled={!there}
                className="max-w-full max-md:h-11"
              >
                <span className="truncate">{place!.name}</span>
                {!there && <span className="label">· {m.coding_not_connected()}</span>}
              </ToggleGroupItem>
            )
          })}
        </ToggleGroup>
      </div>
      {none && <Nowhere text={m.coding_none_connected()}>{m.coding_see_spaces()}</Nowhere>}
      {space && !ready && (
        <Standing
          key={`${space.id} ${who.id}`}
          name={who.name}
          space={space.place!.name}
          spaceId={space.id}
          container={!!space.container}
          standing={standing}
          error={looked.error}
          looking={looked.isPending}
        />
      )}
      {space && ready && (
        <Directory
          key={space.id}
          spaceId={space.id}
          path={directory}
          recent={looked.data?.recent ?? []}
          wrong={wrong}
          set={(path) => {
            changed()
            choices.change((now) => ({
              ...now,
              directories: { ...now.directories, [space.id]: path },
            }))
          }}
        />
      )}
    </div>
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

/** Why one cannot work on a machine yet, and what to run there about it. */
function Standing({
  name,
  space,
  spaceId,
  container,
  standing,
  error,
  looking,
}: {
  name: string
  space: string
  spaceId: string
  container: boolean
  standing?: CodingStanding
  error: unknown
  looking: boolean
}) {
  const [again, setAgain] = useState(false)
  if (looking || again)
    return <output className="ui text-muted-foreground">{m.coding_looking({ name, space })}</output>
  async function look() {
    setAgain(true)
    // Should that fail, what was so before is still shown.
    await lookAgain(spaceId).catch(() => {})
    setAgain(false)
  }
  const unclear = !!error || !standing || !!standing.failure
  const command = !standing?.installed ? standing?.installCommand : standing.signInCommand
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
      {unclear ? (
        <Why
          reason={{
            text: m.coding_unclear({ name, space }),
            detail: standing?.failure && plain(standing.failure),
          }}
        />
      ) : (
        <p className="ui text-pretty">
          {(standing.installed ? m.coding_signed_out : m.coding_missing)({ name, space })}{" "}
          {command && (container ? m.coding_run_host() : m.coding_run_there())}
        </p>
      )}
      {!unclear && command && <Command>{command}</Command>}
      <div>
        <Button variant="outline" className="max-md:h-11" onClick={() => void look()}>
          {m.coding_look_again()}
        </Button>
      </div>
    </div>
  )
}
