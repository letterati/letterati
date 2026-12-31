import { createClient } from "@connectrpc/connect"
import { keepPreviousData, useInfiniteQuery, useQuery } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import {
  ContextEnd,
  ContextService,
  type GetContextTextRequest,
  RequestPart,
} from "@rpc/letterati/v1/contexts_pb"
import {
  type CacheUse,
  CacheUse_State as State,
  CacheUse_Why as Why,
  type ModelCall,
} from "@rpc/letterati/v1/timeline_pb"

import { short } from "./context"
import { transport } from "./core"
import { providerName } from "./models"
import { plain } from "./plain"
import { span } from "./when"

const api = createClient(ContextService, transport)

/** An agent's contexts, those that are in use first. */
export const useContexts = (agentId: string, conversationId = "") =>
  useInfiniteQuery({
    queryKey: ["contexts", agentId, conversationId],
    queryFn: ({ pageParam: before, signal }) =>
      api.listContexts({ agentId, conversationId, before }, { signal }),
    initialPageParam: 0,
    // Those in use stand before the others whatever their numbers are, and are on the
    // first page only.
    getNextPageParam: (last) =>
      last.older ? last.contexts.findLast((c) => c.closed)?.number : undefined,
    placeholderData: keepPreviousData,
  })

export const useContext = (agentId: string, id: string) =>
  useQuery({
    queryKey: ["context", agentId, id],
    queryFn: ({ signal }) => api.getContext({ agentId, id }, { signal }),
  })

/** What a model was sent in a step. Until that is there, it is what the one before it was
 * sent, with the step that this is of. */
export const useRequest = (agentId: string, contextId: string, step: bigint) =>
  useQuery({
    queryKey: ["context", agentId, contextId, String(step)],
    queryFn: async ({ signal }) => ({
      step,
      sent: await api.getContextStep({ agentId, contextId, step }, { signal }),
    }),
    staleTime: Infinity,
    placeholderData: keepPreviousData,
  })

/** One text in that, once somebody wants to read it. */
export const useText = (
  agentId: string,
  contextId: string,
  step: bigint,
  what: GetContextTextRequest["what"],
  wanted: boolean,
) =>
  useQuery({
    queryKey: ["context", agentId, contextId, String(step), what.case, what.value],
    queryFn: async ({ signal }) =>
      (await api.getContextText({ agentId, contextId, step, what }, { signal })).text,
    enabled: wanted,
    staleTime: Infinity,
  })

/** A number of tokens; a dash for one that the provider did not report. */
export const tokens = (count?: bigint) => (count === undefined ? "—" : short(Number(count)))

export const percent = (share: number) => `${Math.round(share * 100)}%`

/** What was neither read from the cache nor written to it, where that is known. */
export const uncached = ({ inputTokens, cachedTokens, writtenTokens }: ModelCall) =>
  inputTokens === undefined || cachedTokens === undefined
    ? undefined
    : inputTokens - cachedTokens - (writtenTokens ?? 0n)

/** A time that has passed, in no more than its two largest units. */
export function gap(ms: number) {
  const seconds = Math.round(ms / 1000)
  const unit = seconds < 60 ? 1 : seconds < 86_400 ? 60 : 3600
  return seconds > 0 ? span(Math.floor(seconds / unit) * unit) : m.timeline_seconds({ seconds: 0 })
}

/** Why a context ended; nothing while it is in use. */
export const endName = (end: ContextEnd) =>
  ({
    [ContextEnd.UNSPECIFIED]: "",
    [ContextEnd.LONG]: m.contexts_end_long(),
    [ContextEnd.NAP]: m.contexts_end_nap(),
    [ContextEnd.INSTRUCTIONS]: m.contexts_end_instructions(),
    [ContextEnd.MOVED]: m.contexts_end_moved(),
  })[end] ?? ""

export const partName = (part: RequestPart) =>
  ({
    [RequestPart.UNSPECIFIED]: "",
    [RequestPart.SYSTEM]: m.contexts_part_system(),
    [RequestPart.TOOLS]: m.contexts_part_tools(),
    [RequestPart.ROOM]: m.contexts_part_room(),
    [RequestPart.MEMORY]: m.contexts_part_memory(),
    [RequestPart.SKILLS]: m.contexts_part_skills(),
    [RequestPart.HEARD]: m.contexts_part_heard(),
    [RequestPart.STEP]: m.contexts_part_step(),
    [RequestPart.RESULT]: m.contexts_part_result(),
    [RequestPart.SUMMARY]: m.contexts_part_summary(),
    [RequestPart.NOTE]: m.contexts_part_note(),
    [RequestPart.NOW]: m.contexts_part_now(),
  })[part] ?? ""

export const modelName = (provider: string, model: string) =>
  `${providerName(provider)} · ${plain(model)}`

/** Whether a step read less out of the cache than it should have. */
export const fellShort = (use?: CacheUse) =>
  use?.state === State.PARTIAL || use?.state === State.MISS

const whyName = (why: Why) =>
  ({
    [Why.UNSPECIFIED]: "",
    [Why.UNREPORTED]: m.cache_why_unreported(),
    [Why.NOT_COUNTED]: m.cache_why_not_counted(),
    [Why.NOT_CACHED]: m.cache_why_not_cached(),
    [Why.MODEL]: m.cache_why_model(),
    [Why.EXPIRED]: m.cache_why_expired(),
    [Why.CHANGED]: m.cache_why_changed(),
    [Why.NO_TOOLS]: m.cache_why_no_tools(),
    [Why.PROVIDER]: m.cache_why_provider(),
  })[why] ?? ""

/** How a call used the cache, in a few words. Where they stand alone, and not in a
 * column of their own, they say that it is about the cache. */
export function cacheName({ cache, inputTokens, cachedTokens }: ModelCall, alone: boolean) {
  const share = percent(Number(cachedTokens ?? 0n) / Math.max(Number(inputTokens ?? 0n), 1))
  const why = whyName(cache?.why ?? Why.UNSPECIFIED)
  switch (cache?.state) {
    case State.FIRST:
      return m.cache_first()
    case State.HIT:
      return (alone ? m.cache_hit_long : m.cache_hit)({ share })
    case State.PARTIAL: {
      const words = (alone ? m.cache_partial_long : m.cache_partial)({ share })
      // That the provider missed the rest says no more than that already.
      return cache.why === Why.PROVIDER ? words : `${words} · ${why}`
    }
    case State.MISS:
      return `${(alone ? m.cache_miss_long : m.cache_miss)()} · ${why}`
    case State.UNKNOWN:
      return `${(alone ? m.cache_unknown_long : m.cache_unknown)()} · ${why}`
    default:
      return ""
  }
}

/** The same where there is hardly any room: how much came out of the cache, or that
 * nothing did. */
export function cacheShare({ cache, inputTokens, cachedTokens }: ModelCall) {
  switch (cache?.state) {
    case State.FIRST:
      return m.cache_first()
    case State.HIT:
    case State.PARTIAL:
      return percent(Number(cachedTokens ?? 0n) / Math.max(Number(inputTokens ?? 0n), 1))
    case State.MISS:
      return m.cache_miss()
    default:
      return "—"
  }
}

/** The rule by which it was judged; nothing for a hit. */
export function cacheRule({ cache, provider, model }: ModelCall, sinceMs?: number) {
  if (cache?.state === State.FIRST) return m.cache_first_rule()
  switch (cache?.why) {
    case Why.UNREPORTED:
      return m.cache_rule_unreported()
    case Why.NOT_COUNTED:
      return m.cache_rule_not_counted()
    case Why.NOT_CACHED:
      return m.cache_rule_not_cached()
    case Why.MODEL:
      return m.cache_rule_model({
        before: modelName(cache.beforeProvider, cache.beforeModel),
        after: modelName(provider, model),
      })
    case Why.EXPIRED: {
      const kept = span(cache.keptSeconds)
      return sinceMs === undefined
        ? m.cache_rule_expired_plain({ kept })
        : m.cache_rule_expired({ gap: gap(sinceMs), kept })
    }
    case Why.CHANGED:
      return m.cache_rule_changed()
    case Why.NO_TOOLS:
      return m.cache_rule_no_tools()
    case Why.PROVIDER:
      return m.cache_rule_provider({ count: tokens(cache.expectedTokens) })
    default:
      return ""
  }
}
