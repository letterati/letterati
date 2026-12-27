import { once } from "node:events"
import { readFile } from "node:fs/promises"
import { createServer } from "node:http"
import type { AddressInfo } from "node:net"
import { json } from "node:stream/consumers"

/** Speaks as much of Vocu's API as it takes to say something aloud, in voices of its own. */
export async function voices(...all: { id: string; name: string }[]) {
  const sound = await readFile(
    new URL("../../internal/voices/opus/testdata/tone.mp3", import.meta.url),
  )
  const asked: string[] = []
  const server = createServer(async (req, res) => {
    if (req.method === "GET") {
      res.setHeader("content-type", "application/json")
      return void res.end(JSON.stringify({ status: 200, data: all }))
    }
    const { contents } = (await json(req)) as { contents: { voiceId: string; text: string }[] }
    for (const { voiceId, text } of contents) asked.push(`${voiceId}: ${text}`)
    res.setHeader("content-type", "audio/mpeg")
    res.end(sound)
  })
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  return {
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
    /** What was said, and by which voice. */
    asked,
    close() {
      server.closeAllConnections()
      server.close()
    },
  }
}
