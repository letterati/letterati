import { ConnectError, createClient } from "@connectrpc/connect"
import { QueryClient, useMutation, useQueries, useQuery } from "@tanstack/react-query"

import { transport } from "@/lib/core"
import { m } from "@/paraglide/messages"
import { getLocale } from "@/paraglide/runtime"
import {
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

/** The providers' names are the same in every language; ChatGPT's says which
 * of the two ways to OpenAI it is. A compatible one has the name it was given. */
export const providerName = (id: string) =>
  ({
    chatgpt: m.provider_chatgpt(),
    anthropic: "Anthropic",
    openai: "OpenAI",
    gemini: "Gemini",
    openrouter: "OpenRouter",
  })[id] ??
  (known(id)?.name || m.problem_no_provider())

/** A number of tokens, for people. */
export const written = (tokens: number) => tokens.toLocaleString(getLocale())

export const useModels = (options?: { poll: boolean }) =>
  useQuery({
    queryKey: settings,
    queryFn: ({ signal }) => api.getModels({}, { signal }),
    refetchInterval: options?.poll ? 2_000 : false,
  })

export interface Model {
  /** Tells apart the same model from two providers. */
  value: string
  label: string
  provider: string
  id: string
  /** Whether it can search the web. */
  searches: boolean
}

export const model = (provider: string, id: string, name = id, searches = false): Model => ({
  value: `${provider}/${id}`,
  label: name || id,
  provider,
  id,
  searches,
})

export const chooseChat = (to: Model) =>
  api.setUsage({ usage: { id: "chat", provider: to.provider, model: to.id } })

/** Chooses what searches the web for agents; without a model, each one's own does,
 * if it can. */
export const chooseSearch = (to?: { provider: string; model: string }) =>
  api.setUsage({ usage: { id: "search", ...to } })

/** Which of a provider's models turns recordings into words. The core knows the same
 * ones; a compatible provider's the user has to know. */
export const transcriber = (provider: string) =>
  ({ gemini: "gemini-transcribe-1", openai: "gpt-transcribe" })[provider]

/** Chooses what turns the user's recordings into words; without a model, nothing
 * does. */
export const chooseHearing = (to?: { provider: string; model: string }) =>
  api.setUsage({ usage: { id: "hearing", ...to } })

/** Makes sure of a model that is chosen later on, as the core does when one is
 * chosen: it says why when a compatible provider's is of no use to an agent. */
export const tryModel = async (to: { provider: string; model: string }) => {
  if (isCompatible(to.provider)) await api.tryModel(to)
}

const offered = async (provider: string, signal?: AbortSignal) => {
  const { models } = await api.listProviderModels({ provider }, { signal })
  return models.map((o) => model(provider, o.id, o.name, o.searches))
}

/** Chooses what a provider suggests. */
export async function chooseFirst(
  provider: string,
  choose: (model: Model) => unknown = chooseChat,
) {
  const [first] = await offered(provider)
  if (first) await choose(first)
  await queries.invalidateQueries({ queryKey: settings })
}

/** What each of the providers offers, or why it does not say. */
export const useOffers = (providers: string[]) =>
  useQueries({
    queries: providers.map((provider) => ({
      queryKey: ["offer", provider],
      queryFn: ({ signal }: { signal: AbortSignal }) => offered(provider, signal),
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
 * not about a provider. */
export function reason(error: unknown): Reason | undefined {
  const problem = ConnectError.from(error).findDetails(ModelProblemSchema)[0]
  return problem && explain(problem)
}

/** Whether another model may help an agent that got no answer. A provider that
 * refuses the request itself no longer has this one, or not for such a request;
 * the rest is about the provider, whatever the model. */
export const isAboutModel = ({ kind }: ModelProblem) => kind === ModelProblem_Kind.BAD_REQUEST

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
    [ModelProblem_Kind.TOO_SMALL]: m.problem_too_small,
  }[kind]
  const words = {
    provider: called || providerName(id),
    least: written(told()?.smallestContext ?? 0),
  }
  return { text: (text ?? m.problem_unknown)(words), detail }
}
