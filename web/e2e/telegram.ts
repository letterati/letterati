import { once } from "node:events"
import { createServer, type ServerResponse } from "node:http"
import { json } from "node:stream/consumers"

/** Where the core is told to find Telegram. */
export const port = 57881

interface Bot {
  id: number
  name: string
  user: string
}

interface Asked {
  offset?: number
  timeout?: number
  text?: string
  rich_message?: { markdown: string }
}

const no = (res: ServerResponse, error_code: number, description: string) =>
  res.writeHead(error_code).end(JSON.stringify({ ok: false, error_code, description }))

/** Speaks as much of Telegram's Bot API as the core asks for, for one bot. */
export async function telegram(token: string, bot: Bot) {
  const updates: { update_id: number; message: object }[] = []
  const sent: string[] = []
  const waiting = new Set<() => void>()
  let refused: { code: number; description: string } | undefined
  const wake = () => {
    for (const go of waiting) go()
    waiting.clear()
  }
  const server = createServer(async (req, res) => {
    const ok = (result: unknown) => void res.end(JSON.stringify({ ok: true, result }))
    const { offset = 0, timeout = 0, text, rich_message } = (await json(req)) as Asked
    const [, whose, method] = req.url!.split("/")
    if (whose !== `bot${token}`) return void no(res, 401, "Unauthorized")
    switch (method) {
      case "getMe":
        return ok({ id: bot.id, is_bot: true, first_name: bot.name, username: bot.user })
      case "getUpdates": {
        const next = () => updates.filter((u) => u.update_id >= offset)
        if (next().length === 0 && timeout > 0)
          await new Promise<void>((resolve) => {
            waiting.add(resolve)
            setTimeout(resolve, 1000)
          })
        return ok(next())
      }
      case "sendRichMessage":
      case "sendMessage":
        if (refused) return void no(res, refused.code, refused.description)
        sent.push(rich_message?.markdown ?? text!)
        return ok({ message_id: 1000 + sent.length })
      default:
        return void no(res, 404, "Not Found")
    }
  })
  server.listen(port, "127.0.0.1")
  await once(server, "listening")
  return {
    /** What the bot said. */
    sent,
    /** Kim writes to the bot. */
    write(text: string) {
      const id = updates.length + 1
      const from = { id: 7, is_bot: false, first_name: "Kim", username: "kim_7" }
      const date = Math.floor(Date.now() / 1000)
      const chat = { id: from.id, type: "private" }
      updates.push({ update_id: id, message: { message_id: id, date, from, chat, text } })
      wake()
    },
    /** The bot's messages are refused from now on, or taken again. */
    refuse(how?: typeof refused) {
      refused = how
    },
    close() {
      server.closeAllConnections()
      server.close()
    },
  }
}
