import { Code, ConnectError } from "@connectrpc/connect"
import { type ReactNode, type RefObject, useState } from "react"

import { Lacking, Place, usePlace } from "@/coding-place"
import { SettingsLine } from "@/coding-settings"
import {
  asConfigured,
  choices,
  inviteCoding,
  isMissing,
  openCoding,
  type Settings,
  type Work,
  vendors,
} from "@/lib/coding"
import type { Kept } from "@/lib/files"
import { short } from "@/lib/path"
import { plain } from "@/lib/plain"
import { homely } from "@/lib/spaces"
import { isGone } from "@/lib/talk"
import { useWorkbench, WorkbenchButton, WorkbenchPane } from "@/workbench"
import { m } from "@/paraglide/messages"
import type { RoomPlace } from "@rpc/letterati/v1/rooms_pb"

interface Outcome {
  opened: boolean
  failed?: string
}

/** What it takes to bring a coding agent into a room, a new one or one that is
 * there. */
export interface CodingOpening {
  /** Where it is going to work, or else what is to be chosen first. */
  where: ReactNode
  /** Nothing is to be chosen first. */
  clear: boolean
  /** Where it works and what it works with, for the foot of the box. */
  tools: ReactNode
  /** What stands beside the page, if something is open there. */
  beside: ReactNode
  /** Opens the room. What keeps it from that is said at the place where it can
   * be changed, or else returned. */
  open(id: string, text: string, files: Kept[]): Promise<Outcome>
  /** Brings it into a room that is there, with the id it is to have. */
  invite(id: string, roomId: string): Promise<Outcome>
  /** What it is to have, for whoever brings it in otherwise. Without it, `failed` says
   * what keeps it from that, unless it stands where it can be changed. */
  take(): { work?: Work; failed?: string }
}

const no = (failed?: string): Outcome => ({ opened: false, failed })

/** `vendor` is the one that was chosen, if one was; `changed` is called when
 * what kept the room from being opened may be so no more. `fixed` is where the room
 * works, if that is said. */
export function useCodingOpening(
  vendor: string | undefined,
  changed: () => void,
  fixed?: RoomPlace,
  /** For a page with room for a terminal beside it, where what is lacking is put right: what
   * one writes in there. */
  field?: RefObject<HTMLTextAreaElement | null>,
): CodingOpening | undefined {
  const [wrong, setWrong] = useState<string>()
  const [placing, setPlacing] = useState(false)
  const place = usePlace(vendor, { fixed })
  const at = useWorkbench(vendor, place, !!field)
  if (!vendor) return undefined
  const who = vendors[vendor]!
  const { spaces, space, asleep, ready, standing, directory, create } = place
  const settings = place.settings ?? asConfigured

  const wrongly = (why: string) => {
    setWrong(why)
    // There it can be put right.
    setPlacing(true)
    return {}
  }

  const away = fixed && m.room_place_away({ space: fixed.spaceName })

  function take(): { work?: Work; failed?: string } {
    setWrong(undefined)
    if (away && !space) return { failed: away }
    if (!space || !directory) return wrongly(m.coding_directory_none())
    // What is said while the machine starts is taken up once it has.
    if (!ready && !asleep) return { failed: m.coding_not_ready({ name: who.name }) }
    return {
      work: {
        // The room says it.
        ...(fixed
          ? { spaceId: "", directory: "", createDirectory: false }
          : { spaceId: space.id, directory, createDirectory: create }),
        vendor: who.vendor,
        // What was chosen for another machine may not be possible on this one.
        settings: { ...settings, free: settings.free && !standing?.notFree },
      },
    }
  }

  async function bring(run: (work: Work) => Promise<unknown>): Promise<Outcome> {
    const { work, failed } = take()
    if (!work) return no(failed)
    try {
      await run(work)
      return { opened: true }
    } catch (error) {
      if (isMissing(error)) {
        if (fixed) return no(m.coding_no_directory({ directory: plain(fixed.directory) }))
        wrongly(m.coding_directory_missing())
        return no()
      }
      if (isGone(error)) return no(m.files_gone())
      const { code } = ConnectError.from(error)
      if (code === Code.FailedPrecondition) return no(m.coding_not_opened())
      if (code === Code.PermissionDenied) {
        wrongly(m.coding_directory_not_made())
        return no()
      }
      return no(code === Code.InvalidArgument ? m.chat_too_long() : m.models_failed())
    }
  }

  let where: ReactNode = m.coding_directory_none()
  if (wrong) where = wrong
  else if (away && spaces && !space) where = away
  else if (!space || !directory) {
    if (spaces?.length === 0) where = m.coding_no_space()
  } else {
    const names = { name: who.name, space: plain(space.place!.name) }
    if (asleep) where = m.coding_starting(names)
    else if (place.looked.isPending) where = m.coding_looking(names)
    else if (at.step)
      where = (at.step === "install" ? m.coding_installing : m.coding_signing_in)(names)
    else if (!ready)
      where = (
        <Lacking key={space.id} who={who} place={place} setUp={at.beside ? at.setUp : undefined} />
      )
    else
      where = m.coding_works_in({
        space: names.space,
        directory: plain(short(homely(directory, space))),
      })
  }

  return {
    where,
    beside: field && <WorkbenchPane bench={at} place={place} field={field} />,
    clear: !wrong && ready && !!directory,
    take,
    tools: (
      <>
        <Place
          place={place}
          changed={() => {
            setWrong(undefined)
            changed()
          }}
          open={placing}
          setOpen={setPlacing}
          terminal={at.terminal}
        />
        {field && <WorkbenchButton bench={at} place={place} />}
        {/* Where it cannot work yet there is nothing to choose. */}
        {ready && (
          <>
            {/* On a phone there is no room for all of it in one line. */}
            <span className="basis-full md:hidden" />
            <SettingsLine
              vendor={who.vendor}
              settings={settings}
              choose={(to: Settings) =>
                choices.change((now) => ({ ...now, settings: { ...now.settings, [vendor]: to } }))
              }
              offer={standing}
              notFree={standing?.notFree}
              user={space?.place?.user}
            />
          </>
        )}
      </>
    ),
    open: (id, text, files) =>
      bring((work) => openCoding({ ...work, id, text, fileIds: files.map((f) => f.id) })),
    invite: (id, roomId) => bring((work) => inviteCoding({ ...work, id, roomId })),
  }
}
