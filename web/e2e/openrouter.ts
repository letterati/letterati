import { once } from "node:events"
import { createServer, type ServerResponse } from "node:http"
import type { AddressInfo } from "node:net"

/** What the model does when it is asked: it calls tools, or its host refuses. */
export type Step =
  | { calls: [tool: string, args: object][]; after?: Promise<unknown> }
  | { status: number; message: string }

/** Speaks as much of OpenRouter's API as the core asks for. The model does
 * the steps in turn, and has nothing more to say once they are done. */
export async function openRouter() {
  const steps: Step[] = []
  const server = createServer((req, res) => {
    req.resume()
    if (req.url?.endsWith("/chat/completions")) return void answer(res, steps.shift())
    res.writeHead(200, { "content-type": "application/json" })
    const models = ["swift-1", "swift-2"].map((id) => ({
      id: `birds/${id}`,
      name: id,
      supported_parameters: ["tools"],
    }))
    res.end(JSON.stringify({ data: req.url?.endsWith("/models") ? models : {} }))
  })
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  return {
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
    will: (...next: Step[]) => void steps.push(...next),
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
