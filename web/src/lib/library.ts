import { createClient } from "@connectrpc/connect"
import { queryOptions } from "@tanstack/react-query"

import { StickerService } from "@rpc/letterati/v1/stickers_pb"

import { transport } from "./core"

const api = createClient(StickerService, transport)

/** What stickers and custom emoji an agent collected, and those it deleted. */
export const libraryOf = (agentId: string) =>
  queryOptions({
    queryKey: ["stickers", agentId],
    queryFn: ({ signal }) => api.listStickers({ agentId }, { signal }),
  })

/** All that was done to one of them. */
export const changesOf = (id: string) =>
  queryOptions({
    queryKey: ["stickers", "changes", id],
    queryFn: ({ signal }) => api.listStickerChanges({ id }, { signal }),
  })

/** The custom emoji that the user can put on what is said in a conversation. */
export const emojiFor = (conversationId: string) =>
  queryOptions({
    queryKey: ["stickers", "emoji", conversationId],
    queryFn: ({ signal }) => api.listEmojiFor({ conversationId }, { signal }),
    // One opens the picker again and again.
    staleTime: 60_000,
    retry: 1,
  })
