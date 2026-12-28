import { type BrowserContext, expect, test } from "@playwright/test"

export interface Report {
  pageId: string
  visible?: boolean
  focused?: boolean
  uses?: string
  idleMs?: string
  messageSounds?: boolean
}

const reported = new WeakMap<BrowserContext, Report[]>()

/** What the pages of a browser told the core of themselves, the latest last. For the tests
 * of a file that calls pagesLeave. */
export const toldOf = (context: BrowserContext) => reported.get(context)!

/** Has the user be at no page any more when a test of this file is over. A browser that is
 * closed says nothing of its pages. For 15 seconds the core would take the user to be at
 * them in the next test, or in the next file but one if the one between is quick, so what
 * they would have said is said for them. */
export function pagesLeave() {
  test.beforeEach(({ context }) => {
    const all: Report[] = []
    context.on("request", (r) => {
      if (r.url().endsWith("/ReportPage")) all.push(r.postDataJSON() as Report)
    })
    reported.set(context, all)
  })
  test.afterEach(async ({ context, request, baseURL }) => {
    await Promise.all(context.pages().map((page) => page.close()))
    const pages = new Set(toldOf(context).map((r) => r.pageId))
    await Promise.all(
      [...pages].map(async (pageId) => {
        const res = await request.post("/rpc/letterati.v1.SystemService/ReportPage", {
          data: { pageId, number: 1_000_000 },
          headers: { origin: baseURL! },
        })
        expect(res.status(), await res.text()).toBe(200)
      }),
    )
  })
}
