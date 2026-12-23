import { Code, ConnectError } from "@connectrpc/connect"
import { type ReactNode, useState } from "react"

import { Place, usePlace } from "@/coding-place"
import { SettingsLine } from "@/coding-settings"
import { asConfigured, choices, isMissing, openCoding, type Settings, vendors } from "@/lib/coding"
import { whole } from "@/lib/path"
import { m } from "@/paraglide/messages"

/** What the page that opens a room needs for a coding agent. */
export interface CodingOpening {
  /** Asks where it is to work. */
  place: ReactNode
  /** What it works with, for the foot of the box. */
  tools: ReactNode
  /** Opens the room. What keeps it from that is said at the place where it can
   * be changed, or else returned. */
  open(id: string, text: string): Promise<{ opened: boolean; failed?: string }>
}

const no = (failed?: string) => ({ opened: false, failed })

/** `vendor` is the one that was chosen, if one was; `changed` is called when
 * what kept the room from being opened may be so no more. */
export function useCodingOpening(
  vendor: string | undefined,
  changed: () => void,
): CodingOpening | undefined {
  const [wrong, setWrong] = useState<string>()
  const place = usePlace(vendor)
  if (!vendor) return undefined
  const who = vendors[vendor]!
  const { space, ready, standing } = place
  const settings = place.settings ?? asConfigured

  const wrongly = (why: string) => {
    setWrong(why)
    return no()
  }

  return {
    place: (
      <Place
        who={who}
        place={place}
        wrong={wrong}
        changed={() => {
          setWrong(undefined)
          changed()
        }}
      />
    ),
    tools: (
      <SettingsLine
        settings={settings}
        choose={(to: Settings) =>
          choices.change((now) => ({ ...now, settings: { ...now.settings, [vendor]: to } }))
        }
        standing={standing}
        user={space?.place?.user}
      />
    ),
    async open(id, text) {
      setWrong(undefined)
      const directory = place.directory.trim()
      if (!space) return no(m.coding_choose_space())
      if (!ready) return no(m.coding_not_ready({ name: who.name }))
      if (!directory) return wrongly(m.coding_directory_none())
      if (!whole(directory)) return wrongly(m.coding_directory_whole())
      try {
        await openCoding({
          id,
          spaceId: space.id,
          directory,
          vendor: who.vendor,
          // What was chosen for another machine may not be possible on this one.
          settings: { ...settings, free: settings.free && !standing?.notFree },
          text,
        })
        return { opened: true }
      } catch (error) {
        if (isMissing(error)) return wrongly(m.coding_directory_missing())
        const { code } = ConnectError.from(error)
        if (code === Code.FailedPrecondition) return no(m.coding_not_opened())
        return no(code === Code.InvalidArgument ? m.chat_too_long() : m.models_failed())
      }
    },
  }
}
