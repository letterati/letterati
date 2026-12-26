import { once } from "node:events"
import { createServer, type ServerResponse } from "node:http"
import type { AddressInfo } from "node:net"
import { json } from "node:stream/consumers"

import { expect, type Page } from "@playwright/test"

/** What the model does when it is asked: it calls tools, says what it found on
 * the web, or its host refuses. */
export type Step =
  | { calls: [tool: string, args: object][]; after?: Promise<unknown> }
  | { found: string; at: string; after?: Promise<unknown> }
  | { status: number; message: string }

/** Speaks as much of OpenRouter's API as the core asks for. The model does
 * the steps in turn, and has nothing more to say once they are done. A model
 * may have steps of its own, to tell apart agents that are awake at once. Other
 * servers speak the same way, with other models. */
export async function openRouter(birds = ["swift-1", "swift-2"]) {
  const steps: Step[] = []
  const own = new Map<string, Step[]>()
  /** What the model was shown last, as it was sent. */
  let shown = ""
  /** The efforts it was asked for, in turn. */
  const efforts: (string | undefined)[] = []
  const server = createServer(async (req, res) => {
    if (req.url?.endsWith("/chat/completions")) {
      const { model, messages, reasoning, reasoning_effort } = (await json(req)) as {
        model: string
        messages: unknown
        reasoning?: { effort: string }
        reasoning_effort?: string
      }
      efforts.push(reasoning?.effort ?? reasoning_effort)
      shown = JSON.stringify(messages)
      return void answer(res, (own.get(model) ?? steps).shift())
    }
    req.resume()
    res.writeHead(200, { "content-type": "application/json" })
    const models = birds.map((id) => ({
      id: `birds/${id}`,
      name: id,
      supported_parameters: ["tools"],
      reasoning: { supported_efforts: ["max", "high", "low"] },
      architecture: { input_modalities: ["text", "image"] },
    }))
    res.end(JSON.stringify({ data: req.url?.endsWith("/models") ? models : {} }))
  })
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  return {
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
    shown: () => shown,
    efforts,
    will: (...next: Step[]) => void steps.push(...next),
    willAs: (model: string, ...next: Step[]) =>
      void own.set(model, [...(own.get(model) ?? []), ...next]),
    close: () => {
      server.closeAllConnections()
      server.close()
    },
  }
}

async function answer(res: ServerResponse, step: Step = { calls: [] }) {
  if ("status" in step) {
    res.writeHead(step.status, { "content-type": "application/json" })
    res.end(JSON.stringify({ error: { code: step.status, message: step.message } }))
    return
  }
  await step.after
  if ("found" in step) {
    const annotations = [{ type: "url_citation", url_citation: { url: step.at, title: "A page" } }]
    const delta = { content: step.found, annotations }
    res.writeHead(200, { "content-type": "text/event-stream" })
    res.end(`data: ${JSON.stringify({ choices: [{ delta, finish_reason: "stop" }] })}\n\n`)
    return
  }
  const tool_calls = step.calls.map(([name, args], index) => ({
    index,
    id: `call_${index}`,
    type: "function",
    function: { name, arguments: JSON.stringify(args) },
  }))
  const chunk = {
    id: "gen-1",
    model: "birds/swift-1",
    choices: [
      {
        index: 0,
        delta: { role: "assistant", content: "", tool_calls },
        finish_reason: tool_calls.length > 0 ? "tool_calls" : "stop",
      },
    ],
    usage: { prompt_tokens: 10, completion_tokens: 5 },
  }
  res.writeHead(200, { "content-type": "text/event-stream" })
  res.end(`data: ${JSON.stringify(chunk)}\n\ndata: [DONE]\n\n`)
}

/** Connects a provider, with swift-1 for the default. An agent has to be there,
 * or the letter to one. */
export async function connected(page: Page) {
  const provider = await openRouter()
  await page.goto("/")
  const box = page.getByRole("textbox").first()
  await expect(box).toBeVisible()
  const headers = { origin: new URL(page.url()).origin }
  const call = async (method: string, data: object) => {
    const res = await page.request.post(`/rpc/letterati.v1.ModelService/${method}`, {
      data,
      headers,
    })
    expect(res.status(), await res.text()).toBe(200)
  }
  await call("Connect", { provider: "openrouter", key: "sk-or-v1-test", baseUrl: provider.url })
  const swift = { provider: "openrouter", model: "birds/swift-1" }
  await call("SetModels", { usage: "chat", list: { models: [swift] } })
  await page.reload()
  await expect(box).toBeVisible()
  return provider
}
