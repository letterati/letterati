import { highlight } from "./highlight"
import type { Written } from "./shiki"

/** What is asked of it. The answer goes to the port that comes with it. */
export interface Asked {
  rows: Written[]
  of: string
}

onmessage = async ({ data: { rows, of }, ports: [port] }: MessageEvent<Asked>) => {
  // Without an answer it stays plain, which is no fault that anybody has to hear of.
  const parts = await highlight(rows, of).catch(() => undefined)
  // oxlint-disable-next-line unicorn/require-post-message-target-origin -- a port has none
  if (parts) port!.postMessage(parts)
  port!.close()
}
