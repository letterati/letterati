import type { BrowserContext, Page } from "@playwright/test"

/** Counts what the pages of a browser are asked to play, whether or not the machine has
 * a loudspeaker. */
export const countNotes = (context: BrowserContext) =>
  context.addInitScript(() => {
    const start = OscillatorNode.prototype.start
    OscillatorNode.prototype.start = function (...when) {
      const { dataset } = document.documentElement
      dataset.notes = String(Number(dataset.notes ?? 0) + 1)
      start.apply(this, when)
    }
  })

/** How many notes a page has begun to play. */
export const notes = (page: Page) =>
  page.evaluate(() => Number(document.documentElement.dataset.notes ?? 0))
