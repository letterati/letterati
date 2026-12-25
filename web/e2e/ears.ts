import { once } from "node:events"
import { createServer } from "node:http"
import type { AddressInfo } from "node:net"
import { buffer } from "node:stream/consumers"

import { expect, type Page } from "@playwright/test"

/** Speaks as much of OpenAI's API as it takes to turn recordings into words. */
export async function ears() {
  const asked: { name: string; size: number }[] = []
  let next: { words: string } | { status: number; message: string } = { words: "It rains." }
  let held: Promise<unknown> | undefined
  const server = createServer(async (req, res) => {
    const raw = await buffer(req)
    res.setHeader("content-type", "application/json")
    if (!req.url!.endsWith("/audio/transcriptions"))
      return void res.end(JSON.stringify({ data: [{ id: "swift-3" }] }))
    const form = await new Response(new Uint8Array(raw), {
      headers: { "content-type": req.headers["content-type"]! },
    }).formData()
    const { name, size } = form.get("file") as File
    asked.push({ name, size })
    const answer = next
    await held
    if ("words" in answer) return void res.end(JSON.stringify({ text: answer.words }))
    res.statusCode = answer.status
    res.end(JSON.stringify({ error: { message: answer.message } }))
  })
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  return {
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
    /** The recordings it got. */
    asked,
    /** What it answers from now on. */
    will: (answer: typeof next) => void (next = answer),
    /** It does not answer until what this returns is called. */
    hold() {
      const { promise, resolve } = Promise.withResolvers<void>()
      held = promise
      return resolve
    },
    close() {
      server.closeAllConnections()
      server.close()
    },
  }
}

/** Asks the core something about the models, as the page of the settings does. */
export async function ask(page: Page, method: string, data: object) {
  const headers = { origin: new URL(page.url()).origin }
  const res = await page.request.post(`/rpc/letterati.v1.ModelService/${method}`, { data, headers })
  expect(res.status(), await res.text()).toBe(200)
}
