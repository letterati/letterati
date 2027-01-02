import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { queryOptions, useMutation, useQuery } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import {
  type CodingAgent,
  CodingAgentService,
  type CodingProblem,
  CodingProblem_Kind as Problem,
  type CodingSettings,
  type CodingStanding,
  CodingVendor,
} from "@rpc/letterati/v1/coding_agents_pb"
import { GrantMode, type Space } from "@rpc/letterati/v1/spaces_pb"

import { type Model, type Offer, unlisted } from "./coding-models"
import { listen, transport } from "./core"
import { locale } from "./look"
import type { Person } from "./mention"
import { queries } from "./models"
import type { Place } from "./directories"
import { shared } from "./preference"
import { known } from "./rooms"
import { zone } from "./talk"
import { nameOf, vendors } from "./vendors"
import { when } from "./when"

export { nameOf, vendors }

export const api = createClient(CodingAgentService, transport)

/** The one in a room, by the id its words have. */
export const personOf = ({ id, vendor }: Pick<CodingAgent, "id" | "vendor">): Person => ({
  ...vendors[nameOf(vendor)]!,
  id,
})

/** Without what a message carries besides. */
export type Settings = Pick<CodingSettings, "model" | "effort" | "free">
export const asConfigured: Settings = { model: "", effort: "", free: false }

/** What was chosen last, for the next room. */
interface Choices {
  spaceId: string
  /** By the Space. */
  directories: Record<string, string>
  /** The one of these that is to be made first, or that was, as `madeAt` has it. */
  made: string
  /** By the coding agent. */
  settings: Record<string, Settings>
  /** The models chosen lately, by the coding agent, the latest first. */
  models: Record<string, Model[]>
  /** What applied when nothing was chosen, by the Space and the coding agent,
   * when it was looked at last. */
  usual: Record<string, Usual>
}

interface Usual {
  /** Not there when the coding agent does not tell. */
  model?: Model
  effort: string
}

/** Without what a message carries besides. */
const model = ({ id, name, provider, efforts }: Model): Model => ({ id, name, provider, efforts })

function readModel(of: unknown): Model[] {
  const { id, name, provider, efforts } = (of ?? {}) as Partial<Model>
  return typeof id === "string" &&
    typeof name === "string" &&
    typeof provider === "string" &&
    Array.isArray(efforts) &&
    efforts.every((e) => typeof e === "string")
    ? [{ id, name, provider, efforts }]
    : []
}

const entries = (of: unknown) => Object.entries(of && typeof of === "object" ? of : {})

export function readChoices(kept: string | null): Choices {
  let found: Record<string, unknown> = {}
  try {
    found = (JSON.parse(kept ?? "null") ?? {}) as typeof found
  } catch {
    // Then there is none.
  }
  const { spaceId, made } = found
  return {
    spaceId: typeof spaceId === "string" ? spaceId : "",
    made: typeof made === "string" ? made : "",
    directories: Object.fromEntries(
      entries(found.directories).filter(([, path]) => typeof path === "string"),
    ),
    settings: Object.fromEntries(
      entries(found.settings).flatMap(([id, s]: [string, Partial<Settings> | null]) =>
        typeof s?.model === "string" && typeof s.effort === "string"
          ? [[id, { model: s.model, effort: s.effort, free: s.free === true }]]
          : [],
      ),
    ),
    models: Object.fromEntries(
      entries(found.models).flatMap(([id, used]) =>
        Array.isArray(used) ? [[id, used.flatMap(readModel)]] : [],
      ),
    ),
    usual: Object.fromEntries(
      entries(found.usual).flatMap(([id, u]: [string, Partial<Usual> | null]) =>
        typeof u?.effort === "string"
          ? [[id, { model: readModel(u.model)[0], effort: u.effort }]]
          : [],
      ),
    ),
  }
}

export const choices = shared("letterati.coding", readChoices)

const madeAt = ({ spaceId, directory }: Place) => `${spaceId} ${directory}`

/** Whether a directory is to be made first. It does no harm once it was. */
export const isNewThere = ({ made }: Choices, place: Place) => made === madeAt(place)

/** Notes where to work. */
export const settle = (place: Place, create: boolean) =>
  choices.change((now) => ({
    ...now,
    spaceId: place.spaceId,
    directories: { ...now.directories, [place.spaceId]: place.directory },
    made: create ? madeAt(place) : "",
  }))

/** Notes that a model was chosen. */
export const chose = (vendor: string, chosen: Model) =>
  choices.change((now) => {
    const others = (now.models[vendor] ?? []).filter((o) => o.id !== chosen.id)
    const models = [model(chosen), ...others].slice(0, 5)
    return { ...now, models: { ...now.models, [vendor]: models } }
  })

/** Notes what was found on a machine. */
export function noted(now: Choices, spaceId: string, standings: CodingStanding[]): Choices {
  const found = standings
    .filter((s) => s.installed && s.signedIn && !s.failure)
    .map((s) => {
      const of = s.models.find((o) => o.id === s.model) ?? (s.model && unlisted(s.model))
      const usual: Usual = { model: of ? model(of) : undefined, effort: s.effort }
      return [`${spaceId} ${nameOf(s.vendor)}`, usual]
    })
  return { ...now, usual: { ...now.usual, ...Object.fromEntries(found) } }
}

/** What a coding agent has on a machine as far as this browser knows without
 * asking there, which takes a while. Nothing when it could not even name the
 * model that is chosen. */
export function remembered(
  { models, usual }: Choices,
  spaceId: string,
  vendor: string,
  chosen: string,
): Offer | undefined {
  const own = usual[`${spaceId} ${vendor}`]
  if (!own) return undefined
  const all = [...(own.model ? [own.model] : []), ...(models[vendor] ?? [])]
  if (chosen && !all.some((o) => o.id === chosen)) return undefined
  return {
    model: own.model?.id ?? "",
    effort: own.effort,
    models: all.filter((o, i) => all.findIndex((k) => k.id === o.id) === i),
  }
}

/** What a coding agent lacks on a machine, in words. */
export const lacks = ({ installed, vendor }: Pick<CodingStanding, "installed" | "vendor">) =>
  !installed
    ? m.coding_missing
    : vendor === CodingVendor.PI
      ? m.coding_no_models
      : m.coding_signed_out

/** Those one can work in: an agent's own are its private place. */
export const offered = (spaces: Space[]) =>
  spaces.filter((s) => !s.grants.some((g) => g.mode === GrantMode.EXCLUSIVE))

const looked = (spaceId: string, again = false) =>
  queryOptions({
    queryKey: ["coding", "standings", spaceId],
    queryFn: async ({ signal }) => {
      const found = await api.lookAround({ spaceId, again }, { signal })
      choices.change((now) => noted(now, spaceId, found.standings))
      return found
    },
    // The core keeps it for as long.
    staleTime: 5 * 60_000,
  })

/** How each of them stands on a machine. */
export const useStandings = (spaceId: string, enabled: boolean) =>
  useQuery({ ...looked(spaceId), enabled })

const programs = ["coding", "programs"]

/** How each of them stands in a Space, whoever has it, and how one signs in. The user may
 * have been elsewhere to sign in: it is asked again when they come back. */
export const usePrograms = (spaceId: string, enabled = true) =>
  useQuery({
    queryKey: [...programs, spaceId],
    queryFn: async ({ signal }) => (await api.listCodingPrograms({ spaceId }, { signal })).programs,
    refetchOnWindowFocus: "always",
    enabled,
  })

export const useProgramsAgain = (spaceId: string) =>
  useMutation({
    mutationFn: async () => (await api.listCodingPrograms({ spaceId, again: true })).programs,
    onSuccess: (found) => queries.setQueryData([...programs, spaceId], found),
  })

/** Somebody signed in, or a code came or went, which the core tells as a change to the
 * Spaces. It knows for itself what has to be looked at anew. */
let told: bigint | undefined
listen(({ spaces }) => {
  if (spaces === told) return
  const first = told === undefined
  told = spaces
  if (first) return
  void queries.invalidateQueries({ queryKey: programs })
  void queries.invalidateQueries({ queryKey: ["coding", "standings"] })
})

/** How the one in a room stands where it works, whoever has that Space. */
export function useStanding(
  roomId: string,
  { spaceId, vendor }: Pick<CodingAgent, "spaceId" | "vendor">,
  enabled: boolean,
) {
  const { data, error } = useQuery({
    queryKey: ["coding", "standings", spaceId, roomId],
    queryFn: async ({ signal }) => {
      const found = await api.lookAround({ roomId }, { signal })
      choices.change((now) => noted(now, spaceId, found.standings))
      return found
    },
    staleTime: 5 * 60_000,
    enabled,
  })
  return { standing: standingOf(data?.standings, vendor), error }
}

export const lookAgain = (spaceId: string) =>
  queries.fetchQuery({ ...looked(spaceId, true), staleTime: 0 })

export const standingOf = (standings: CodingStanding[] | undefined, vendor: CodingVendor) =>
  standings?.find((s) => s.vendor === vendor)

/** Where the user had work done, on all machines, the latest first. */
export const usePlaces = (enabled: boolean) =>
  useQuery({
    queryKey: ["coding", "places"],
    queryFn: async ({ signal }) =>
      (await api.listRecentPlaces({}, { signal })).places.map(({ spaceId, directory }): Place => ({
        spaceId,
        directory,
      })),
    enabled,
  })

/** The directories in one, of which those of the last stay until the next are there. A
 * machine that is stopped starts for it, which may take longer than one call waits. */
export const useDirectories = (spaceId: string, path: string, prefix: string, enabled: boolean) =>
  useQuery({
    queryKey: ["coding", "directories", spaceId, path, prefix],
    queryFn: ({ signal }) => api.listDirectories({ spaceId, path, prefix }, { signal }),
    enabled,
    placeholderData: (before, query) => (query?.queryKey[2] === spaceId ? before : undefined),
    staleTime: 10_000,
    retry: (tries, error) => tries < 3 && ConnectError.from(error).code === Code.FailedPrecondition,
  })

export const isMissing = (error: unknown) =>
  !!error && ConnectError.from(error).code === Code.NotFound

/** Where one is to work, and with what. There is no Space and no directory where the
 * room says that. */
export interface Work {
  spaceId: string
  directory: string
  /** It is to be made first. */
  createDirectory: boolean
  vendor: CodingVendor
  settings: Settings
}

/** Opens a room with one, and waits until the page knows it. */
export async function openCoding(
  work: Work & {
    id: string
    text: string
    fileIds: string[]
  },
) {
  await known(work.id, () =>
    api.openCodingRoom({ ...work, timeZone: zone, language: locale.get() }),
  )
}

/** Brings one into a room that is there. */
export const inviteCoding = (work: Work & { id: string; roomId: string }) =>
  api.inviteCodingAgent({ ...work, language: locale.get() })

/** Why it cannot go on, and what the user can do about it. */
export function trouble(
  { kind }: CodingProblem,
  {
    name,
    space,
    directory,
    again,
  }: {
    name: string
    space: string
    directory: string
    /** When there is some of the quota again, as far as that is known. */
    again?: number
  },
  { vendor, own }: Partial<Pick<CodingAgent, "vendor" | "own">> = {},
): { text: string; todo: string } {
  switch (kind) {
    case Problem.SIGNED_OUT:
      return {
        text: (vendor === CodingVendor.PI ? m.coding_no_models : m.coding_signed_out)({
          name,
          space,
        }),
        todo: m.coding_signed_out_do(),
      }
    case Problem.MISSING:
      return { text: m.coding_missing({ name, space }), todo: m.coding_missing_do() }
    case Problem.LIMIT:
      return {
        text: m.coding_limit({ name }),
        todo: again ? m.coding_limit_until({ when: when(again) }) : m.coding_limit_do(),
      }
    case Problem.MODEL:
      return { text: m.coding_no_model(), todo: m.coding_no_model_do() }
    case Problem.BUSY:
      return { text: m.coding_busy({ name }), todo: m.coding_again_do() }
    case Problem.DIRECTORY:
      return { text: m.coding_no_directory({ directory }), todo: m.coding_no_directory_do() }
    case Problem.NOT_FREE:
      return {
        text: m.coding_not_free_there({ name }),
        // There nobody has to change it: the core has, and says so in the menu.
        todo: own ? m.coding_not_free_own_do() : m.coding_not_free_do(),
      }
    case Problem.ENDED:
      return { text: m.coding_ended({ name }), todo: m.coding_ended_do() }
    case Problem.EXCLUSIVE:
      return { text: m.coding_exclusive({ space }), todo: m.coding_exclusive_do() }
    case Problem.LEFT:
      return { text: m.coding_left({ space }), todo: m.coding_left_do() }
    case Problem.TAKEN:
      return { text: m.coding_taken({ space }), todo: m.coding_taken_do() }
    // Of a compaction, about which there is nothing to do.
    case Problem.NOTHING:
      return { text: m.compact_nothing(), todo: "" }
    case Problem.LATE:
      return { text: m.compact_late(), todo: "" }
    default:
      return { text: m.coding_other({ name }), todo: m.coding_again_do() }
  }
}
