import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { queryOptions, useQuery } from "@tanstack/react-query"

import { marks } from "@/marks"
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

import { transport } from "./core"
import { locale } from "./look"
import type { Person } from "./mention"
import { queries } from "./models"
import { shared } from "./preference"
import { known } from "./rooms"
import { zone } from "./talk"

export const api = createClient(CodingAgentService, transport)

/** Those there are, as everybody else has a name, a portrait and a colour. */
export const vendors: Record<string, Person & { vendor: CodingVendor }> = {
  codex: { id: "codex", vendor: CodingVendor.CODEX, name: "Codex", mark: marks.box, hue: 160 },
  claude: {
    id: "claude",
    vendor: CodingVendor.CLAUDE,
    name: "Claude Code",
    mark: marks.burst,
    hue: 62,
  },
  antigravity: {
    id: "antigravity",
    vendor: CodingVendor.ANTIGRAVITY,
    name: "Antigravity",
    mark: marks.ring,
    hue: 285,
  },
  pi: { id: "pi", vendor: CodingVendor.PI, name: "Pi", mark: marks.pi, hue: 225 },
}

/** The one in a room, by the id its words have. */
export const personOf = ({ id, vendor }: CodingAgent): Person => ({
  ...Object.values(vendors).find((v) => v.vendor === vendor)!,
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
  /** By the coding agent. */
  settings: Record<string, Settings>
  /** The models chosen lately, by the coding agent, the latest first. */
  models: Record<string, string[]>
}

const entries = (of: unknown) => Object.entries(of && typeof of === "object" ? of : {})

export function readChoices(kept: string | null): Choices {
  let found: Record<string, unknown> = {}
  try {
    found = (JSON.parse(kept ?? "null") ?? {}) as typeof found
  } catch {
    // Then there is none.
  }
  const { spaceId } = found
  return {
    spaceId: typeof spaceId === "string" ? spaceId : "",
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
        Array.isArray(used) ? [[id, used.filter((u) => typeof u === "string")]] : [],
      ),
    ),
  }
}

export const choices = shared("letterati.coding", readChoices)

/** Notes that a model was chosen. */
export const chose = (vendor: string, model: string) =>
  choices.change((now) => {
    const others = (now.models[vendor] ?? []).filter((id) => id !== model)
    return { ...now, models: { ...now.models, [vendor]: [model, ...others].slice(0, 5) } }
  })

/** Those through whom a coding agent reaches models, which it knows by an id.
 * One that is not here is shown by that. */
const providers: Record<string, string> = {
  anthropic: "Anthropic",
  cerebras: "Cerebras",
  deepseek: "DeepSeek",
  google: "Google",
  groq: "Groq",
  minimax: "MiniMax",
  mistral: "Mistral",
  moonshotai: "Moonshot AI",
  openai: "OpenAI",
  openrouter: "OpenRouter",
  xai: "xAI",
  zai: "Z.ai",
}
export const providerName = (id: string) => providers[id] ?? id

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
    queryFn: ({ signal }) => api.lookAround({ spaceId, again }, { signal }),
    // The core keeps it for as long.
    staleTime: 5 * 60_000,
  })

/** How each of them stands on a machine. */
export const useStandings = (spaceId: string, enabled: boolean) =>
  useQuery({ ...looked(spaceId), enabled })

export const lookAgain = (spaceId: string) =>
  queries.fetchQuery({ ...looked(spaceId, true), staleTime: 0 })

export const standingOf = (standings: CodingStanding[] | undefined, vendor: CodingVendor) =>
  standings?.find((s) => s.vendor === vendor)

const listing = (spaceId: string, path: string) =>
  queryOptions({
    queryKey: ["coding", "directory", spaceId, path],
    queryFn: ({ signal }) => api.listDirectories({ spaceId, path }, { signal }),
    staleTime: 10_000,
  })

export const useDirectory = (spaceId: string, path: string, enabled: boolean) =>
  useQuery({ ...listing(spaceId, path), enabled })

export const isMissing = (error: unknown) =>
  !!error && ConnectError.from(error).code === Code.NotFound

/** Opens a room with one, and waits until the page knows it. */
export async function openCoding(request: {
  id: string
  spaceId: string
  directory: string
  vendor: CodingVendor
  settings: Settings
  text: string
  fileIds: string[]
  /** Who comes with it, if somebody does. */
  agentId?: string
}) {
  // The core wants a whole path, and says what is not there.
  const { path } = await queries.fetchQuery(listing(request.spaceId, request.directory))
  await known(request.id, () =>
    api.openCodingRoom({
      ...request,
      directory: path,
      timeZone: zone,
      language: locale.get(),
    }),
  )
}

/** Why it cannot go on, and what the user can do about it. */
export function trouble(
  { kind }: CodingProblem,
  { name, space, directory }: { name: string; space: string; directory: string },
  vendor?: CodingVendor,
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
      return { text: m.coding_limit({ name }), todo: m.coding_limit_do() }
    case Problem.MODEL:
      return { text: m.coding_no_model(), todo: m.coding_no_model_do() }
    case Problem.BUSY:
      return { text: m.coding_busy({ name }), todo: m.coding_again_do() }
    case Problem.DIRECTORY:
      return { text: m.coding_no_directory({ directory }), todo: m.coding_no_directory_do() }
    case Problem.NOT_FREE:
      return { text: m.coding_not_free_there({ name }), todo: m.coding_not_free_do() }
    case Problem.ENDED:
      return { text: m.coding_ended({ name }), todo: m.coding_ended_do() }
    case Problem.EXCLUSIVE:
      return { text: m.coding_exclusive({ space }), todo: m.coding_exclusive_do() }
    default:
      return { text: m.coding_other({ name }), todo: m.coding_again_do() }
  }
}
