import { once } from "node:events"
import { createServer } from "node:http"
import type { AddressInfo } from "node:net"
import { json } from "node:stream/consumers"

/** A program on somebody's own computer: it wants no key, and takes its time to
 * load swift:7b. mute:2b calls no tools. Without a list it has none of its
 * models. */
export async function computer(list?: object[]) {
  const { promise: loaded, resolve: load } = Promise.withResolvers<void>()
  const server = createServer(async (req, res) => {
    if (list && req.url === "/v1/models") {
      res.writeHead(200, { "content-type": "application/json" })
      return void res.end(JSON.stringify({ object: "list", data: list }))
    }
    if (req.url !== "/v1/chat/completions") {
      res.writeHead(404, { "content-type": "text/plain" })
      return void res.end("404 page not found")
    }
    const asked = (await json(req)) as { model: string; tools: { function: { name: string } }[] }
    if (asked.model === "swift:7b") await loaded
    const calls = { index: 0, id: "a", function: { name: asked.tools[0]!.function.name } }
    const delta = asked.model === "mute:2b" ? { content: "I can." } : { tool_calls: [calls] }
    res.writeHead(200, { "content-type": "text/event-stream" })
    res.end(`data: ${JSON.stringify({ choices: [{ delta, finish_reason: "stop" }] })}\n\n`)
  })
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  return {
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}/v1`,
    load,
    close: () => server.close(),
  }
}
