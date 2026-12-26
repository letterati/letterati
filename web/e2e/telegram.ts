import { once } from "node:events"
import { createServer, type IncomingMessage, type ServerResponse } from "node:http"
import { buffer } from "node:stream/consumers"

/** Where the core is told to find Telegram. */
export const port = 27881

interface Bot {
  id: number
  name: string
  user: string
}

interface Asked {
  offset?: number
  timeout?: number
  text?: string
  name?: string
  rich_message?: { markdown: string }
  file_id?: string
  photo?: File
  document?: File
}

const no = (res: ServerResponse, error_code: number, description: string) =>
  res.writeHead(error_code).end(JSON.stringify({ ok: false, error_code, description }))

/** What a method is asked with: JSON, or a form when a file comes along. */
async function read(req: IncomingMessage): Promise<Asked> {
  const [raw, type = ""] = [await buffer(req), req.headers["content-type"]]
  if (!type.startsWith("multipart/")) return JSON.parse(raw.toString() || "{}") as Asked
  const form = await new Response(new Uint8Array(raw), {
    headers: { "content-type": type },
  }).formData()
  return Object.fromEntries(form) as Asked
}

const kim = { id: 7, name: "Kim", user: "kim_7" }

/** Speaks as much of Telegram's Bot API as the core asks for, for one bot. */
export async function telegram(token: string, bot: Bot) {
  const updates: { update_id: number; message: object }[] = []
  const sent: string[] = []
  const waiting = new Set<() => void>()
  const files: Buffer[] = []
  let refused: { code: number; description: string; method?: string } | undefined
  const wake = () => {
    for (const go of waiting) go()
    waiting.clear()
  }
  const server = createServer(async (req, res) => {
    const ok = (result: unknown) => void res.end(JSON.stringify({ ok: true, result }))
    const asked = await read(req)
    const { offset = 0, timeout = 0, text, rich_message } = asked
    if (req.url!.startsWith(`/file/bot${token}/`))
      return void res.end(files[Number(req.url!.split("/").at(-1))])
    const [, whose, method] = req.url!.split("/")
    if (whose !== `bot${token}`) return void no(res, 401, "Unauthorized")
    if (refused && (refused.method ? refused.method === method : method!.startsWith("send")))
      return void no(res, refused.code, refused.description)
    switch (method) {
      case "getMe":
        return ok({ id: bot.id, is_bot: true, first_name: bot.name, username: bot.user })
      case "getMyName":
        return ok({ name: bot.name })
      case "setMyName":
        bot.name = asked.name!
        return ok(true)
      case "setMyProfilePhoto":
        return ok(true)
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
        sent.push(rich_message?.markdown ?? text!)
        return ok({ message_id: 1000 + sent.length })
      case "sendPhoto":
      case "sendDocument": {
        const file = (asked.photo ?? asked.document)!
        sent.push(`${method} ${file.name}, ${file.size} bytes`)
        return ok({ message_id: 1000 + sent.length })
      }
      case "getFile":
        return ok({ file_id: asked.file_id, file_path: `photos/${asked.file_id}` })
      default:
        return void no(res, 404, "Not Found")
    }
  })
  server.listen(port, "127.0.0.1")
  await once(server, "listening")
  return {
    /** What the bot said. */
    sent,
    /** Kim writes to the bot, or sends it a photo or a voice message with a caption. So
     * does anybody else who is given. What is from somebody was theirs first, and is
     * only forwarded. */
    write(text: string, photo?: Buffer, voice?: Buffer, who = kim, from?: string) {
      const id = updates.length + 1
      const by = { id: who.id, is_bot: false, first_name: who.name, username: who.user }
      const date = Math.floor(Date.now() / 1000)
      const chat = { id: by.id, type: "private" }
      const said = voice
        ? { caption: text, voice: { file_id: `${files.push(voice) - 1}`, duration: 4 } }
        : photo
          ? { caption: text, photo: [{ file_id: `${files.push(photo) - 1}`, width: 9, height: 9 }] }
          : { text }
      const origin = from && {
        forward_origin: { type: "hidden_user", sender_user_name: from, date },
      }
      updates.push({
        update_id: id,
        message: { message_id: id, date, from: by, chat, ...said, ...origin },
      })
      wake()
    },
    /** The bot's messages are refused from now on, all or those of one method, or
     * taken again. */
    refuse(how?: typeof refused) {
      refused = how
    },
    close() {
      server.closeAllConnections()
      server.close()
    },
  }
}
