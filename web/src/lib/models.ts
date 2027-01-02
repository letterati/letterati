import { timestampMs } from "@bufbuild/protobuf/wkt"
import { ConnectError, createClient } from "@connectrpc/connect"
import { QueryClient, useMutation, useQueries, useQuery } from "@tanstack/react-query"

import { transport } from "@/lib/core"
import { m } from "@/paraglide/messages"
import { getLocale } from "@/paraglide/runtime"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type ChosenModel,
  type GetModelsResponse,
  type ModelProblem,
  ModelProblem_Kind,
  ModelProblemSchema,
  ModelService,
} from "@rpc/letterati/v1/models_pb"

export const api = createClient(ModelService, transport)

const settings = ["models"]

/** Whether the core never got it. A browser drops what it is about to ask when
 * the networks of its computer change, as they do beside the core whenever it
 * has a container made or taken away. */
const dropped = (error: unknown) => ConnectError.from(error).cause instanceof TypeError

/** Nothing else is tried again on its own: whether a provider refused or is out of
 * reach, the owner is told at once. Coming back to the page asks anew. */
export const queries = new QueryClient({
  defaultOptions: {
    queries: { retry: (times, error) => times < 2 && dropped(error), retryDelay: 500 },
  },
})

/** What the page knows, once it has asked. */
const told = () => queries.getQueryData<GetModelsResponse>(settings)
const known = (id: string) => told()?.providers.find((p) => p.id === id)

/** Whether it is a server of the user's choice, which nobody else can say
 * anything about. */
export const isCompatible = (id: string) => !!known(id)?.compatible

/** The APIs that such a server may speak, as they are called everywhere. */
export const apis = { openai: "OpenAI", anthropic: "Anthropic" } as const
export type Api = keyof typeof apis

/** Whether such a server may turn recordings into words: Anthropic's API has nothing for
 * that. */
export const mayTranscribe = (id: string) => known(id)?.api === "openai"

/** The providers' names are the same in every language; ChatGPT's says which
 * of the two ways to OpenAI it is. A compatible one has the name it was given. */
export const providerName = (id: string) =>
  ({
    chatgpt: m.provider_chatgpt(),
    anthropic: "Anthropic",
    openai: "OpenAI",
    gemini: "Gemini",
    openrouter: "OpenRouter",
    vocu: "Vocu",
  })[id] ??
  (known(id)?.name || m.problem_no_provider())

/** The connected providers that have models. One that only makes speech has none, and is
 * nowhere to be chosen among them. */
export const modelProviders = (all?: GetModelsResponse) =>
  all?.providers.filter((p) => p.connected && !p.onlySpeaks).map((p) => p.id) ?? []
export const hasModels = (all: GetModelsResponse) => modelProviders(all).length > 0

/** A number of tokens, for people. */
export const written = (tokens: number) => tokens.toLocaleString(getLocale())

export const useModels = (options?: { every?: number }) =>
  useQuery({
    queryKey: settings,
    queryFn: ({ signal }) => api.getModels({}, { signal }),
    refetchInterval: options?.every ?? false,
  })

export interface Model {
  /** Tells apart the same model from two providers. */
  value: string
  label: string
  provider: string
  id: string
  /** Whether it can search the web. */
  searches: boolean
  /** The efforts it takes, or, without them, nobody has said. */
  efforts?: string[]
}

export const model = (
  provider: string,
  id: string,
  name = id,
  searches = false,
  efforts?: string[],
): Model => ({
  value: `${provider}/${id}`,
  label: name || id,
  provider,
  id,
  searches,
  efforts,
})

/** Which model of which provider, and in a list with which effort: empty for the model's
 * own. Without one it has what it had in the list. One of a list as the core has it says,
 * too, which efforts to offer where its provider's list does not. */
export type Target = Pick<ChosenModel, "provider" | "model" | "effort"> & { efforts?: string[] }

export const same = (a?: Target, b?: Target) => a?.provider === b?.provider && a?.model === b?.model

/** What models are for: to talk with, to talk with others in private chats, for what
 * Letterati does by itself, to search the web with, to draw, and to turn the user's recordings
 * into words. An agent may have models of its own for all but the last. */
export const ownUses = ["chat", "outside", "background", "search", "draw"] as const
export const uses = [...ownUses, "hearing"] as const
export type Use = (typeof uses)[number]

export const purpose = (use: Use) =>
  ({
    chat: m.use_chat,
    outside: m.use_outside,
    background: m.use_background,
    search: m.use_search,
    draw: m.use_draw,
    hearing: m.use_hearing,
  })[use]()

/** The models that everyone has for a use who has none of their own. */
export const listOf = (all: GetModelsResponse | undefined, use: Use): Target[] =>
  all?.[use]?.models ?? []

const sent = (list: Target[]) => ({
  models: list.map(({ provider, model: of, effort }) => ({ provider, model: of, effort })),
})

/** Sets the default list for a use, or an agent's own. Without a list an agent has the
 * default one again. `everywhere` is a model that the agents' own lists are to have as well,
 * or to lack, as the default one does then. */
export const setModels = (use: Use, list?: Target[], agentId?: string, everywhere?: Target) =>
  api.setModels({
    usage: use,
    agentId,
    list: list && sent(list),
    everywhere: everywhere && { provider: everywhere.provider, model: everywhere.model },
  })

/** Puts the models that an agent talks with in order for it, and sets how hard each thinks.
 * Without a list they stand as the user has them in its list again. */
export const arrangeModels = (agentId: string, list?: Target[]) =>
  api.arrangeModels({ agentId, list: list && sent(list) })

/** The models that an agent talks with, in the order in which they are asked. */
export const talksWith = (agent: Agent, all: GetModelsResponse): Target[] =>
  agent.arranged?.list?.models ?? agent.chat?.models ?? listOf(all, "chat")

/** Those of the agents with a list of their own for a use in which a model is, or is not. */
export const withOwn = (agents: Agent[], use: Use, of: Target, has: boolean) =>
  use === "hearing"
    ? []
    : agents.filter((agent) => {
        const own = agent[use]?.models
        return !!own && own.some((one) => same(one, of)) === has
      })

/** Whether a model's provider is connected. One that is not is passed over, and keeps its
 * place. */
export const isConnected = (of: Target, all: GetModelsResponse) =>
  !!all.providers.find((p) => p.id === of.provider)?.connected

/** Which efforts there are to choose for a model in a list, its own default aside: those
 * it takes, as far as its provider's list says, and in any case the one that is set. */
export function effortsOf(
  { provider, model: id, effort, efforts }: Target,
  all: GetModelsResponse,
  offer?: { data?: Model[]; isPending: boolean },
) {
  const listed = offer?.data?.find((o) => o.id === id)
  const usual = efforts ?? all.providers.find((p) => p.id === provider)?.efforts
  const takes = (listed ? listed.efforts : offer?.isPending ? undefined : usual) ?? []
  return effort && !takes.includes(effort) ? [effort, ...takes] : takes
}

/** Which model everyone begins with who has none of their own. */
export const firstOf = (all: GetModelsResponse | undefined) =>
  all && listOf(all, "chat").find((of) => isConnected(of, all))

/** Has everyone talk with a model first who has no models of their own. It comes in
 * place of the one that was first until now. */
export const chooseChat = (to: Target) => {
  const until = firstOf(told())
  const others = listOf(told(), "chat").filter((of) => !same(of, to) && !same(of, until))
  return setModels("chat", [to, ...others])
}

/** Which of a provider's models turns recordings into words. The core knows the same
 * ones; a compatible provider's the user has to know. */
export const transcriber = (provider: string) =>
  ({ gemini: "gemini-transcribe-1", openai: "gpt-transcribe" })[provider]

/** What a provider is used for, by default and by agents with models of their own. */
export function usesOf(provider: string, all: GetModelsResponse, agents: Agent[]) {
  const has = (list?: Target[]) => !!list?.some((of) => of.provider === provider)
  return [
    ...uses.filter((use) => has(listOf(all, use))).map((use) => ({ use, agent: undefined })),
    ...agents.flatMap((agent) =>
      ownUses.filter((use) => has(agent[use]?.models)).map((use) => ({ use, agent })),
    ),
  ]
}

export interface Trouble {
  kind: ModelProblem_Kind
  /** Whether it lasts until the user does something about it. */
  stuck: boolean
  /** When it is asked again. */
  until?: number
}

const lasting = new Set([
  ModelProblem_Kind.NOT_CONNECTED,
  ModelProblem_Kind.AUTH,
  ModelProblem_Kind.LIMIT,
  ModelProblem_Kind.NO_MODEL,
  ModelProblem_Kind.EFFORT,
])

/** All of a provider's models at once. */
export const whole = (provider: string): Target => ({ provider, model: "" })

/** What is wrong with a model now, as far as the core knows, or without one with all of
 * a provider's. What passes by itself may well be over once the time is up that it is
 * not asked for. */
export function troubleOf(of: Target, all: GetModelsResponse): Trouble | undefined {
  if (!isConnected(of, all)) return { kind: ModelProblem_Kind.NOT_CONNECTED, stuck: true }
  const about = all.outages.filter(
    (o) =>
      o.problem?.provider === of.provider &&
      (!o.model || o.model === of.model) &&
      (!o.effort || o.effort === of.effort),
  )
  const found = about
    .map((o) => {
      const kind = o.problem!.kind
      return { kind, stuck: lasting.has(kind), until: o.until && timestampMs(o.until) }
    })
    .filter((t) => t.stuck || t.until)
  // What the user has to do comes before what they can only wait for.
  return found.find((t) => t.stuck) ?? found[0]
}

/** Which of a line of models answers now: the first that is not in trouble. */
export const servesNow = (line: Target[], all: GetModelsResponse) =>
  line.find((of) => !troubleOf(of, all))

/** Makes sure of a model that is chosen later on, as the core does when one is
 * chosen: it says why when one is of no use to an agent. */
export const tryModel = (to: { provider: string; model: string }) => api.tryModel(to)

/** Keeps the user's word that a model takes enough, for which the core has asked. */
export const confirmModel = (of: { provider: string; model: string }) => api.confirmModel(of)

/** What to ask the user before a model is taken of which nobody else can say that it takes
 * enough; nothing when the error is about something else. */
export function doubt(error: unknown, called: string) {
  const problem = ConnectError.from(error).findDetails(ModelProblemSchema)[0]
  if (problem?.kind !== ModelProblem_Kind.CONTEXT) return
  const words = { model: called, least: written(told()?.smallestContext ?? 0) }
  return problem.context
    ? m.context_small({ ...words, length: written(problem.context) })
    : m.context_unknown(words)
}

const offered = async (provider: string, signal?: AbortSignal, draw = false) => {
  const { models } = await api.listProviderModels({ provider, draw }, { signal })
  return models.map((o) => model(provider, o.id, o.name, o.searches, o.efforts))
}

/** Chooses what a provider suggests. */
export async function chooseFirst(provider: string, choose: (model: Target) => unknown) {
  const [first] = await offered(provider)
  if (first) await choose({ provider, model: first.id })
  await queries.invalidateQueries({ queryKey: settings })
}

/** Whether a model can search the web. The core knows the same ones. */
export const searches = ({ provider, model: id }: Target) =>
  ["chatgpt", "openai", "openrouter"].includes(provider) ||
  (provider === "gemini" && id.startsWith("gemini-"))

/** Whether pictures can be drawn with a provider. The core knows the same ones. */
export const canDraw = (provider: string) => ["openai", "gemini", "openrouter"].includes(provider)

/** What each of the providers offers to talk with, or to draw, or why it does not say. */
export const useOffers = (providers: string[], draw = false) =>
  useQueries({
    queries: providers.map((provider) => ({
      queryKey: draw ? ["offer", provider, "draw"] : ["offer", provider],
      queryFn: ({ signal }: { signal: AbortSignal }) => offered(provider, signal, draw),
      staleTime: 5 * 60_000,
    })),
  }).map((query, i) => ({ provider: providers[i]!, ...query }))

/** Changes something about the models, and then shows what is true. */
export const useChange = <T>(change: (value: T) => Promise<unknown>, provider?: string) =>
  useMutation({
    mutationFn: change,
    onSettled: () => {
      if (provider) queries.removeQueries({ queryKey: ["offer", provider] })
      return queries.invalidateQueries({ queryKey: settings })
    },
  })

export interface Reason {
  text: string
  /** What the provider said, in its own words. */
  detail?: string
}

/** Why a provider did not do what it was asked to; nothing when the error is
 * not about a provider. `instead` words what is not about a model. */
export function reason(
  error: unknown,
  instead?: (problem: ModelProblem) => string | undefined,
): Reason | undefined {
  const problem = ConnectError.from(error).findDetails(ModelProblemSchema)[0]
  const text = problem && instead?.(problem)
  return text ? { text, detail: problem.detail } : problem && explain(problem)
}

/** Whether another model may help an agent that got no answer: this one is gone, or
 * of no use, or refused for such a request. The rest is about the provider, whatever
 * the model. */
export const isAboutModel = ({ kind }: ModelProblem) =>
  kind === ModelProblem_Kind.BAD_REQUEST ||
  kind === ModelProblem_Kind.NO_MODEL ||
  kind === ModelProblem_Kind.NO_TOOLS ||
  kind === ModelProblem_Kind.CONTEXT ||
  kind === ModelProblem_Kind.EFFORT

/** Why a model does not answer, in as few words as go beside its name. */
export const briefly = (kind: ModelProblem_Kind) =>
  ({
    [ModelProblem_Kind.UNSPECIFIED]: m.why_failed,
    [ModelProblem_Kind.NOT_CONNECTED]: m.why_not_connected,
    [ModelProblem_Kind.AUTH]: m.why_auth,
    [ModelProblem_Kind.LIMIT]: m.why_limit,
    [ModelProblem_Kind.RATE_LIMITED]: m.why_rate_limited,
    [ModelProblem_Kind.UNAVAILABLE]: m.why_unavailable,
    [ModelProblem_Kind.BAD_REQUEST]: m.why_failed,
    [ModelProblem_Kind.NO_MODEL]: m.why_no_model,
    [ModelProblem_Kind.NO_TOOLS]: m.why_no_tools,
    [ModelProblem_Kind.CONTEXT]: m.why_context,
    [ModelProblem_Kind.EFFORT]: m.why_effort,
  })[kind]()

export function explain({
  kind,
  provider: id,
  providerName: called,
  detail,
}: ModelProblem): Reason {
  if (!id) {
    // Then it was not a provider's doing.
    const none = kind === ModelProblem_Kind.NOT_CONNECTED
    return { text: none ? m.problem_no_model() : m.problem_core() }
  }
  const text = {
    [ModelProblem_Kind.UNSPECIFIED]: m.problem_unknown,
    [ModelProblem_Kind.NOT_CONNECTED]: m.problem_not_connected,
    [ModelProblem_Kind.AUTH]: id === "chatgpt" ? m.problem_login : m.problem_key,
    [ModelProblem_Kind.LIMIT]: m.problem_limit,
    [ModelProblem_Kind.RATE_LIMITED]: m.problem_rate_limited,
    [ModelProblem_Kind.UNAVAILABLE]: m.problem_unavailable,
    [ModelProblem_Kind.BAD_REQUEST]: m.problem_unknown,
    [ModelProblem_Kind.NO_MODEL]: m.problem_no_model_there,
    [ModelProblem_Kind.NO_TOOLS]: m.problem_no_tools,
    [ModelProblem_Kind.CONTEXT]: m.problem_context,
    [ModelProblem_Kind.EFFORT]: m.problem_effort,
  }[kind]
  const words = { provider: called || providerName(id) }
  return { text: (text ?? m.problem_unknown)(words), detail }
}
