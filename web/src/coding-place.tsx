import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { Folder, FolderPlus } from "lucide-react"
import { type ReactNode, useEffect, useRef, useState } from "react"

import { Menu } from "@/coding-menu"
import { Steps } from "@/coding-steps"
import {
  choices,
  isNewThere,
  lacks,
  lookAgain,
  offered,
  settle,
  standingOf,
  usePlaces,
  useStandings,
  vendors,
} from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { last } from "@/lib/path"
import { plain } from "@/lib/plain"
import { api, isAsleep, isThere, refresh, useSpaces } from "@/lib/spaces"
import { useShell } from "@/lib/terminals"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import { PlaceList } from "@/place-list"
import type { CodingStanding } from "@rpc/letterati/v1/coding_agents_pb"
import type { RoomPlace } from "@rpc/letterati/v1/rooms_pb"
import { type Space, SpaceState } from "@rpc/letterati/v1/spaces_pb"
import { Button, buttonVariants } from "@/ui/button"
import { Dialog, DialogContent, DialogTitle } from "@/ui/dialog"

/** Where a coding agent is to work, and how it stands there. Where the room says it,
 * that is `fixed`, and there is nothing to choose. `alone` is for a place that is chosen
 * without a coding agent. */
export function usePlace(
  vendor: string | undefined,
  { fixed, alone = false }: { fixed?: RoomPlace; alone?: boolean } = {},
) {
  const { data, error } = useSpaces()
  const chosen = choices.use()
  const all = data && offered(data.spaces)
  const spaces = fixed ? all?.filter((s) => s.id === fixed.spaceId) : all
  const there = spaces?.filter(isThere)
  const wanted = alone || !!vendor
  const places = usePlaces(wanted && !fixed)
  const recent = places.data?.filter((p) => spaces?.some((s) => s.id === p.spaceId)) ?? []
  const find = (id?: string) => there?.find((s) => s.id === id)
  const space =
    find(chosen.spaceId) ??
    find(recent.find((p) => find(p.spaceId))?.spaceId) ??
    // Where there is only one, nobody has to choose.
    (there?.length === 1 ? there[0] : undefined)
  const asleep = !!space && isAsleep(space)
  const looked = useStandings(space?.id ?? "", !!vendor && !!space && !asleep)
  const standing =
    vendor && !asleep ? standingOf(looked.data?.standings, vendors[vendor]!.vendor) : undefined
  const directory =
    fixed?.directory ??
    ((space &&
      (chosen.directories[space.id] ?? recent.find((p) => p.spaceId === space.id)?.directory)) ||
      "")
  useStarted(vendor ? space : undefined)
  return {
    spaces,
    failed: !!error && !data,
    space,
    asleep,
    looked,
    standing,
    /** It can begin there at once. */
    ready: !!standing && standing.installed && standing.signedIn && !standing.failure,
    fixed,
    recent,
    directory,
    /** The directory is to be made first. */
    create: !!space && !fixed && isNewThere(chosen, { spaceId: space.id, directory }),
    settings: vendor ? chosen.settings[vendor] : undefined,
  }
}

/** Starts a machine that is stopped once it is chosen to work on, so that it may be there
 * before the first words are. Should it stop again meanwhile, what is sent starts it. */
function useStarted(space?: Space) {
  const started = useRef<string>(undefined)
  const { id, state } = space ?? {}
  useEffect(() => {
    if (!id || started.current === id) return
    started.current = id
    // Should it fail, the Space says why.
    if (state === SpaceState.STOPPED) api.startSpace({ spaceId: id }).then(refresh, refresh)
  }, [id, state])
}

export type CodingPlace = ReturnType<typeof usePlace>

/** Where it works, at the foot of the box one writes in. It opens to choose the directory,
 * and the machine with it. */
export function Place({
  place: { spaces, failed, space, fixed, directory, recent, create },
  changed,
  open,
  setOpen,
  terminal = false,
}: {
  place: CodingPlace
  /** Something else was chosen. */
  changed(): void
  open: boolean
  setOpen(open: boolean): void
  /** That of the machine is open beside it. */
  terminal?: boolean
}) {
  const shell = useShell(space?.id ?? "", terminal && open)
  if (!spaces && !failed) return null
  if (fixed)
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
  const Icon = create ? FolderPlus : Folder
  const none = !spaces?.length
  return (
    <Menu
      below={200}
      gives
      onward
      open={open}
      onOpenChange={setOpen}
      label={m.coding_place()}
      className="w-104"
      shows={
        <>
          <Icon className="size-4 text-muted-foreground" />
          <span className="truncate">
            {directory ? plain(last(directory)) : m.coding_directory()}
          </span>
          {space && directory && (
            <span className="shrink-0 text-muted-foreground max-md:hidden">
              {plain(space.place!.name)}
            </span>
          )}
        </>
      }
    >
      {failed || none ? (
        <div className="p-3">
          {failed ? (
            <Why reason={{ text: m.spaces_failed() }} />
          ) : (
            <Nowhere text={m.coding_no_space()}>{m.coding_connect_space()}</Nowhere>
          )}
        </div>
      ) : (
        <>
          <PlaceList
            spaces={spaces}
            recent={recent}
            shell={space && shell ? { spaceId: space.id, directory: shell } : undefined}
            current={space && { spaceId: space.id, directory }}
            choose={(to, make) => {
              changed()
              settle(to, make)
              setOpen(false)
            }}
          />
          {!spaces.some(isThere) && (
            <div className="border-t p-3">
              <Nowhere text={m.coding_none_connected()}>{m.coding_see_spaces()}</Nowhere>
            </div>
          )}
        </>
      )}
    </Menu>
  )
}

/** What is still to be done on a machine before it can work there, or why that is not
 * known. It goes by itself once it can. */
export function Lacking({
  who,
  place: { space, standing, looked, ready, asleep },
  setUp,
}: {
  who: Person
  place: CodingPlace
  /** Does it beside the page. */
  setUp?(): void
}) {
  const [open, setOpen] = useState(false)
  if (!space || asleep || ready || looked.isPending) return null
  const names = { name: who.name, space: plain(space.place!.name) }
  const unclear = !!looked.error || !standing || !!standing.failure
  return (
    <>
      {unclear ? m.coding_unclear(names) : lacks(standing)(names)}{" "}
      <button
        type="button"
        className="text-primary underline underline-offset-3 outline-offset-2 outline-ring focus-visible:outline-2"
        onClick={() => (setUp && !unclear ? setUp() : setOpen(true))}
      >
        {unclear
          ? m.coding_why()
          : !setUp
            ? m.coding_how()
            : standing.installed
              ? m.coding_sign_in()
              : m.coding_install()}
      </button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="text-left sm:max-w-130">
          <DialogTitle>{unclear ? who.name : lacks(standing)(names)}</DialogTitle>
          <Standing {...names} spaceId={space.id} standing={standing} error={looked.error} />
        </DialogContent>
      </Dialog>
    </>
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

/** Why one cannot work on a machine yet, and what to do about it. */
function Standing({
  name,
  space,
  spaceId,
  standing,
  error,
}: {
  name: string
  space: string
  spaceId: string
  standing?: CodingStanding
  error: unknown
}) {
  const [again, setAgain] = useState(false)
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
    <Steps standing={standing} spaceId={spaceId}>
      {button}
    </Steps>
  )
}
