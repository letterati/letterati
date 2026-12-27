import { createClient } from "@connectrpc/connect"
import { useQueries } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import type { GetModelsResponse } from "@rpc/letterati/v1/models_pb"
import { ModelProblem_Kind } from "@rpc/letterati/v1/models_pb"
import { type Voice, VoiceService } from "@rpc/letterati/v1/voices_pb"

import { known } from "./agents"
import { transport } from "./core"
import { briefly, providerName, queries, reason, type Target } from "./models"

const api = createClient(VoiceService, transport)

/** A voice as it is said to the core. */
export type Chosen = Pick<Voice, "provider" | "id" | "name">

/** What is known of it is kept as with a model: whether it is in trouble, and until when. */
export const target = ({ provider, id }: Chosen): Target => ({ provider, model: id })

export const keyOf = ({ provider, id }: Chosen) => `${provider}/${id}`

/** How many an agent may have. The core takes no more. */
export const mostVoices = 6

/** The connected providers that make speech. Those that do nothing else come first: the
 * voices there are the user's own, and others have the same ones for everybody. */
export const speakers = (all: GetModelsResponse) =>
  all.providers
    .filter((p) => p.connected && p.speaks)
    .toSorted((a, b) => Number(b.onlySpeaks) - Number(a.onlySpeaks))
    .map((p) => p.id)

/** Whether a provider has voices that it does not list, to be had by their ids. */
export const hasUnlisted = (provider: string) => provider === "vocu"

/** Gives an agent other voices, or another order of them. */
export const setVoices = (agentId: string, voices: Chosen[]) =>
  known(() =>
    api.setVoices({
      agentId,
      voices: voices.map(({ provider, id, name }) => ({ provider, id, name })),
    }),
  )

/** The voices that the user's accounts have, or why a provider does not say. */
export const useVoices = (providers: string[]) =>
  useQueries({
    queries: providers.map((provider) => ({
      queryKey: ["voices", provider],
      queryFn: async ({ signal }: { signal: AbortSignal }) =>
        (await api.listProviderVoices({ provider }, { signal })).voices,
      staleTime: 60_000,
    })),
  }).map((query, i) => ({ provider: providers[i]!, ...query }))

/** Why a voice does not speak, in as few words as go beside its name. */
export const brieflyOf = (kind: ModelProblem_Kind) =>
  kind === ModelProblem_Kind.NO_MODEL ? m.why_no_voice() : briefly(kind)

/** Why a voice did not speak, or why there is no list of them. */
export function voiceReason(error: unknown) {
  const why = reason(error, (problem) =>
    problem.kind === ModelProblem_Kind.NO_MODEL
      ? m.problem_no_voice_there({ provider: providerName(problem.provider) })
      : undefined,
  )
  return why ?? { text: m.models_failed() }
}

let speaking: AbortController | undefined

/** Has a voice of an agent say a sentence, and is over when it has. Each time costs what
 * its provider asks, so it is only called when the user presses for it. `begins` is called
 * once it can be heard. Another one makes it stop. */
export async function hear(
  agentId: string,
  voice: Chosen,
  until: AbortController,
  begins: () => void,
) {
  speaking?.abort()
  speaking = until
  const { signal } = until
  // Browsers let a page make a sound only from where the user pressed something. The policy
  // of the page lets no player have what did not come from an address, so it is played here.
  const context = new AudioContext()
  try {
    const { provider, id, name } = voice
    const { sound } = await api.tryVoice({ agentId, voice: { provider, id, name } }, { signal })
    const source = context.createBufferSource()
    source.buffer = await context.decodeAudioData(sound.slice().buffer)
    if (signal.aborted) return
    source.connect(context.destination)
    await new Promise<void>((over) => {
      source.addEventListener("ended", () => over())
      signal.addEventListener("abort", () => over())
      source.start()
      begins()
    })
  } catch (error) {
    if (!signal.aborted) throw error
  } finally {
    void context.close()
    // It may have got into trouble, or out of it.
    void queries.invalidateQueries({ queryKey: ["models"] })
  }
}
