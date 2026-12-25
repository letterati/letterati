import { ConnectError, createClient } from "@connectrpc/connect"
import { useMutation, useQuery } from "@tanstack/react-query"
import { useEffect, useState } from "react"

import { m } from "@/paraglide/messages"
import {
  ConnectionProblem_Kind as Problem,
  GrantMode,
  type Space,
  SpaceError_Kind as Refusal,
  SpaceErrorSchema,
  type SpaceGrant,
  SpaceService,
  SpaceState,
} from "@rpc/letterati/v1/spaces_pb"

import { listen, transport } from "./core"
import { queries } from "./models"

export const api = createClient(SpaceService, transport)

const queryKey = ["spaces"]

export const useSpaces = () =>
  useQuery({ queryKey, queryFn: ({ signal }) => api.listSpaces({}, { signal }) })

export const refresh = () => queries.invalidateQueries({ queryKey })

/** What agents did there is asked for on its own: nothing done about a Space
 * waits for it. */
export const logKey = ["space-log"]

/** The core says a number, and another one after every change. */
let told: bigint | undefined
listen(({ spaces }) => {
  const missed = queries.getQueryState(queryKey)?.status === "error"
  if (spaces === told && !missed) return
  told = spaces
  void refresh()
  void queries.invalidateQueries({ queryKey: logKey })
})

/** Does something about the Spaces, and then shows what is true. */
export const useAct = <T = void>(act: (value: T) => Promise<unknown>, mutationKey?: string[]) =>
  useMutation({ mutationKey, mutationFn: act, onSettled: refresh })

/** A try that fails at once would make the page flicker with each of them. It
 * shows what was wrong until a new try takes longer than that. */
export function useSteady(space: Space): Space {
  const [shown, setShown] = useState(space)
  const trying = space.state === SpaceState.CONNECTING || space.state === SpaceState.PREPARING
  const brief = trying && shown.state === SpaceState.FAILED
  useEffect(() => {
    const timer = setTimeout(() => setShown(space), brief ? 1000 : 0)
    return () => clearTimeout(timer)
  }, [space, brief])
  if (!brief) return space
  return { ...space, state: shown.state, problem: shown.problem, retryAt: shown.retryAt }
}

/** Whether the machine has never let the core in: its host key is not
 * confirmed. A container has none, and nobody has to let the core in. */
export const isNew = ({ state, hostKeyFingerprint, hostKeyChanged, container }: Space) =>
  !container && (state === SpaceState.CONFIRM_HOST_KEY ? !hostKeyChanged : !hostKeyFingerprint)

/** How an agent has a Space, in words. */
export const grantText = ({ mode, main }: SpaceGrant) =>
  (mode === GrantMode.EXCLUSIVE ? m.space_exclusive() : m.space_authorized()) +
  (main ? ` · ${m.space_main()}` : "")

/** Why the core did not do what it was asked to. */
export function refusal(error: unknown): { kind?: Refusal; text: string } {
  const kind = ConnectError.from(error).findDetails(SpaceErrorSchema)[0]?.kind
  const text = {
    [Refusal.UNSPECIFIED]: m.models_failed,
    [Refusal.NAME]: m.space_no_name,
    [Refusal.HOST]: m.space_no_host,
    [Refusal.PORT]: m.space_no_port,
    [Refusal.USER]: m.space_no_user,
    [Refusal.NOTE]: m.space_no_note,
    [Refusal.NAME_TAKEN]: m.space_name_taken,
    [Refusal.FINGERPRINT]: m.space_no_fingerprint,
    [Refusal.NOT_ALONE]: m.space_not_alone,
    [Refusal.EXCLUSIVE]: m.space_exclusive_already,
    [Refusal.GRANTED_ALREADY]: m.space_granted_already,
    [Refusal.NOT_GRANTED]: m.space_not_granted,
    [Refusal.NOT_EXCLUSIVE]: m.space_not_exclusive,
    [Refusal.STILL_RUNNING]: m.space_still_running,
    [Refusal.NO_AGENT]: m.space_no_agent,
  }[kind ?? Refusal.UNSPECIFIED]
  return { kind, text: (text ?? m.models_failed)() }
}

/** How a Space stands: in a word, what that means for the user, and what can
 * be done about it. */
export interface Standing {
  word: string
  tone: "done" | "working" | "waiting" | "stuck" | "fault" | "plain"
  text?: string
}

export function standing({ state, problem, place, hostKeyChanged, container }: Space): Standing {
  switch (state) {
    case SpaceState.CONNECTED:
      return { word: m.core_connected(), tone: "done" }
    case SpaceState.DISABLED:
      if (container) return { word: m.space_stopped(), tone: "plain", text: m.space_stopped_text() }
      return { word: m.space_disabled(), tone: "plain", text: m.space_disabled_text() }
    case SpaceState.CONFIRM_HOST_KEY:
      return {
        word: m.space_confirm(),
        tone: "waiting",
        text: hostKeyChanged ? m.space_changed_text() : m.space_confirm_text(),
      }
    case SpaceState.TAKEN:
      return {
        word: m.space_taken(),
        tone: "stuck",
        text: m.space_taken_text({ user: place?.user ?? "" }),
      }
    case SpaceState.KEY_LOST:
      return { word: m.space_key_lost(), tone: "stuck", text: m.space_key_lost_text() }
    case SpaceState.PREPARING:
      return { word: m.space_preparing(), tone: "working", text: m.space_preparing_text() }
    case SpaceState.FAILED:
      return failure(problem?.kind, place?.user ?? "", !!container)
    default:
      return { word: m.core_connecting(), tone: "working", text: m.space_connecting_text() }
  }
}

/** Stuck is what waits for the user. The rest may well mend itself, and the
 * core tries again. */
function failure(kind: Problem | undefined, user: string, container: boolean): Standing {
  switch (kind) {
    case Problem.UNREACHABLE:
      return { word: m.space_unreachable(), tone: "fault", text: m.space_unreachable_text() }
    case Problem.HANDSHAKE:
      return { word: m.space_handshake(), tone: "fault", text: m.space_handshake_text() }
    case Problem.KEY_REFUSED:
      return { word: m.space_refused(), tone: "stuck", text: m.space_refused_text({ user }) }
    case Problem.UNSUPPORTED:
      return { word: m.space_unsupported(), tone: "stuck", text: m.space_unsupported_text() }
    case Problem.INSTALL:
      return {
        word: m.space_install(),
        tone: "stuck",
        text: container ? m.space_install_container_text() : m.space_install_text({ user }),
      }
    case Problem.FORWARDING:
      return { word: m.space_forwarding(), tone: "stuck", text: m.space_forwarding_text() }
    case Problem.DAEMON:
      return { word: m.space_daemon(), tone: "fault", text: m.space_daemon_text() }
    case Problem.NO_DAEMON:
      return { word: m.space_no_daemon(), tone: "stuck", text: m.space_no_daemon_text() }
    case Problem.LOST:
      return { word: m.space_lost(), tone: "fault", text: m.space_lost_text() }
    case Problem.KEEPER:
      return { word: m.space_keeper(), tone: "fault", text: m.space_keeper_text() }
    case Problem.IMAGE:
      return { word: m.space_image(), tone: "fault", text: m.space_image_text() }
    case Problem.ROOM:
      return { word: m.space_room(), tone: "stuck", text: m.space_room_text() }
    case Problem.DOCKER:
      return { word: m.space_docker(), tone: "stuck", text: m.space_docker_text() }
    default:
      return { word: m.space_failed(), tone: "fault", text: m.problem_core() }
  }
}
