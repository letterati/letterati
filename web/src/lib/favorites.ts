import { createClient } from "@connectrpc/connect"
import { useInfiniteQuery, useQuery } from "@tanstack/react-query"
import { useEffect, useRef, useState } from "react"

import { FavoriteService, type ListFavoriteMarksResponse } from "@rpc/letterati/v1/favorites_pb"

import { transport } from "./core"
import { queries } from "./models"

const api = createClient(FavoriteService, transport)

const countKey = (agentId: string) => ["favorites", "count", agentId]
const marksKey = (conversationId: string) => ["favorites", "marks", conversationId]

/** One call after another: of two for the same, the last one pressed has to count. */
let turn: Promise<unknown> = Promise.resolve()

/** Keeps the exchange that a message of an agent belongs to, or no longer. The answer has
 * the messages of it, and what is known of the conversation has it at once. */
export function keep(conversationId: string, eventId: bigint, on: boolean) {
  const done = turn.then(async () => {
    const queryKey = marksKey(conversationId)
    // An answer from before this must not come after it.
    await queries.cancelQueries({ queryKey })
    const res = await api.setFavorite({ conversationId, eventId, on })
    queries.setQueryData<ListFavoriteMarksResponse>(queryKey, (had) => {
      if (!had) return had
      const others = had.eventIds.filter((id) => !res.said.includes(id))
      return { ...had, eventIds: on ? [...others, ...res.said] : others }
    })
    // What was called off before it was there is still to come.
    if (!queries.getQueryData(queryKey)) void queries.invalidateQueries({ queryKey })
    void queries.invalidateQueries({ queryKey: ["favorites", "count"] })
    return res
  })
  turn = done.catch(() => {})
  return done
}

/** How long it shows what belongs to an exchange that was just kept. */
const moment = 2_000

/** Something pressed that was not answered yet. */
interface Click {
  event: bigint
  on: boolean
}

/** What of a conversation the user keeps. `at` is who is at work there, if anybody: what
 * they say still belongs to what is kept already, which is asked again once they are done. */
export function useKept(conversationId: string, at?: string) {
  const { data, refetch } = useQuery({
    queryKey: marksKey(conversationId),
    queryFn: ({ signal }) => api.listFavoriteMarks({ conversationId }, { signal }),
  })
  const [clicks, setClicks] = useState<Click[]>([])
  const [failed, setFailed] = useState<bigint>()
  const [just, setJust] = useState<bigint[]>([])

  const any = !!data && data.eventIds.length > 0
  const was = useRef(at)
  useEffect(() => {
    if (was.current !== at && any) void refetch()
    was.current = at
  }, [at, any, refetch])
  useEffect(() => {
    if (just.length === 0) return undefined
    const over = setTimeout(() => setJust([]), moment)
    return () => clearTimeout(over)
  }, [just])

  async function set(event: bigint, on: boolean) {
    const click = { event, on }
    setClicks((all) => [...all, click])
    setFailed(undefined)
    try {
      const { said, heard } = await keep(conversationId, event, on)
      setJust(on ? [...said, ...heard] : [])
    } catch {
      setFailed(event)
    }
    setClicks((all) => all.filter((one) => one !== click))
  }

  return {
    has: (event: bigint) =>
      clicks.findLast((c) => c.event === event)?.on ?? !!data?.eventIds.includes(event),
    /** Whether it belongs to what was kept just now. */
    isNew: (event: bigint) => just.includes(event),
    failed: (event: bigint) => failed === event,
    set: (event: bigint, on: boolean) => void set(event, on),
  }
}

export const useFavoriteCount = (agentId: string) =>
  useQuery({
    queryKey: countKey(agentId),
    queryFn: ({ signal }) => api.countFavorites({ agentId }, { signal }),
  }).data?.count

/** Those of an agent, the latest first. While one is on the page nothing in it is asked
 * again, so that one that is no longer kept stays until one leaves, and can be kept again. */
export const useFavorites = (agentId: string) =>
  useInfiniteQuery({
    queryKey: ["favorites", "of", agentId],
    queryFn: ({ pageParam, signal }) =>
      api.listFavorites({ agentId, before: pageParam }, { signal }),
    initialPageParam: 0n,
    getNextPageParam: ({ favorites, more }) => (more ? favorites.at(-1)?.id : undefined),
    staleTime: Infinity,
    gcTime: 0,
  })

/** What the agent thought and did in one of them, once somebody wants to see it. */
export const useSteps = (agentId: string, id: bigint, wanted: boolean) =>
  useQuery({
    queryKey: ["favorites", "steps", agentId, String(id)],
    queryFn: async ({ signal }) => {
      const { entries, wakes } = await api.getFavoriteSteps({ agentId, id }, { signal })
      return {
        entries,
        wakes: new Map(wakes.map((w) => [w.id, w])),
        older: false,
        newer: false,
        rooms: [],
      }
    },
    enabled: wanted,
    staleTime: Infinity,
    gcTime: 0,
  })
