import { Code, ConnectError } from "@connectrpc/connect"
import { type ReactNode, useState } from "react"

import { isThere, Place, usePlace } from "@/coding-place"
import { SettingsLine } from "@/coding-settings"
import {
  asConfigured,
  choices,
  inviteCoding,
  isMissing,
  lacks,
  openCoding,
  type Settings,
  type Work,
  vendors,
} from "@/lib/coding"
import type { Kept } from "@/lib/files"
import { short, whole } from "@/lib/path"
import { plain } from "@/lib/plain"
import { isGone } from "@/lib/talk"
import { m } from "@/paraglide/messages"
import { SpaceState } from "@rpc/letterati/v1/spaces_pb"

interface Outcome {
  opened: boolean
  failed?: string
}

/** What it takes to bring a coding agent into a room, a new one or one that is
 * there. */
export interface CodingOpening {
  /** Where it is going to work, or else what is to be chosen first. */
  where: ReactNode
  /** Where it works and what it works with, for the foot of the box. */
  tools: ReactNode
  /** Opens the room. What keeps it from that is said at the place where it can
   * be changed, or else returned. */
  open(id: string, text: string, files: Kept[]): Promise<Outcome>
  /** Brings it into a room that is there, with the id it is to have. */
  invite(id: string, roomId: string): Promise<Outcome>
}

const no = (failed?: string): Outcome => ({ opened: false, failed })

/** `vendor` is the one that was chosen, if one was; `changed` is called when
 * what kept the room from being opened may be so no more. */
export function useCodingOpening(
  vendor: string | undefined,
  changed: () => void,
): CodingOpening | undefined {
  const [wrong, setWrong] = useState<string>()
  const [placing, setPlacing] = useState(false)
  const place = usePlace(vendor)
  if (!vendor) return undefined
  const who = vendors[vendor]!
  const { spaces, space, asleep, ready, standing } = place
  const settings = place.settings ?? asConfigured

  const directory = place.directory.trim()

  const wrongly = (why: string) => {
    setWrong(why)
    // There it can be put right.
    setPlacing(true)
    return no()
  }

  const stands =
    space &&
    (space.state === SpaceState.STARTING ? m.coding_starting : m.coding_stopped)({
      space: space.place!.name,
    })

  async function bring(run: (work: Work) => Promise<unknown>): Promise<Outcome> {
    setWrong(undefined)
    if (!space) return no(m.coding_choose_space())
    if (asleep) {
      // There it can be started.
      setPlacing(true)
      return no(stands)
    }
    if (!ready) return no(m.coding_not_ready({ name: who.name }))
    if (!directory) return wrongly(m.coding_directory_none())
    if (!whole(directory)) return wrongly(m.coding_directory_whole())
    try {
      await run({
        spaceId: space.id,
        directory,
        vendor: who.vendor,
        // What was chosen for another machine may not be possible on this one.
        settings: { ...settings, free: settings.free && !standing?.notFree },
      })
      return { opened: true }
    } catch (error) {
      if (isMissing(error)) return wrongly(m.coding_directory_missing())
      if (isGone(error)) return no(m.files_gone())
      const { code } = ConnectError.from(error)
      if (code === Code.FailedPrecondition) return no(m.coding_not_opened())
      return no(code === Code.InvalidArgument ? m.chat_too_long() : m.models_failed())
    }
  }

  let where: ReactNode = m.coding_directory_none()
  if (wrong) where = wrong
  else if (!space)
    // Where there is none to choose, why not is the thing to say.
    where = !spaces
      ? m.coding_choose_space()
      : spaces.length === 0
        ? m.coding_no_space()
        : spaces.some(isThere)
          ? m.coding_choose_space()
          : m.coding_none_connected()
  else if (asleep) where = stands
  else if (standing && !standing.failure && !ready)
    where = (
      <>
        {lacks(standing)({ name: who.name, space: space.place!.name })}{" "}
        <button
          type="button"
          className="text-primary underline underline-offset-3 outline-offset-2 outline-ring focus-visible:outline-2"
          onClick={() => setPlacing(true)}
        >
          {m.coding_how()}
        </button>
      </>
    )
  else if (standing?.failure || place.looked.error)
    where = m.coding_unclear({ name: who.name, space: space.place!.name })
  else if (!ready) where = m.coding_looking({ name: who.name, space: space.place!.name })
  else if (directory)
    where = m.coding_works_in({ space: space.place!.name, directory: plain(short(directory)) })

  return {
    where,
    tools: (
      <>
        <Place
          who={who}
          place={place}
          wrong={wrong}
          changed={() => {
            setWrong(undefined)
            changed()
          }}
          open={placing}
          setOpen={setPlacing}
        />
        {/* Where it cannot work yet there is nothing to choose. */}
        {ready && (
          <>
            {/* On a phone there is no room for all of it in one line. */}
            <span className="basis-full md:hidden" />
            <SettingsLine
              vendor={who.vendor}
              below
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
