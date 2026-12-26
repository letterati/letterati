import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { useEffect } from "react"

import { NoticeService } from "@rpc/letterati/v1/notices_pb"

import { listen, transport } from "./core"
import { queries } from "./models"
import { store } from "./store"

const api = createClient(NoticeService, transport)
const queryKey = ["notices"]

const unseen = store(false)
/** Whether there is a notice that the user has not seen. */
export const useUnseen = unseen.use

/** The core says a number, and another one after every notice. How it stands with what
 * was sent of them is a matter of messaging. */
let told: string | undefined
listen(({ notices, im }) => {
  unseen.set(notices?.unseen ?? false)
  const now = `${notices?.revision} ${im}`
  if (now === told) return
  told = now
  void queries.invalidateQueries({ queryKey })
})

/** The latest notices. Whoever has the page before them has seen them. */
export function useNotices() {
  const list = useQuery({
    queryKey,
    queryFn: ({ signal }) => api.listNotices({}, { signal }),
    refetchInterval: ({ state }) => state.status === "error" && 10_000,
  })
  const notices = list.data?.notices
  const news = unseen.use()
  useEffect(() => {
    if (!news || !notices?.length) return
    const see = () => {
      if (document.visibilityState === "visible")
        // Not done, it is done the next time.
        void api.seeNotices({ noticeIds: notices.map((n) => n.id) }).catch(() => {})
    }
    see()
    document.addEventListener("visibilitychange", see)
    return () => document.removeEventListener("visibilitychange", see)
  }, [news, notices])
  return list
}
