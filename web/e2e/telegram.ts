import { once } from "node:events"
import { createServer, type ServerResponse } from "node:http"
import { json } from "node:stream/consumers"

/** Where the core is told to find Telegram. */
export const port = 27881

/** Somebody with an account there, or a bot. */
interface Account {
  id: number
  name: string
  user: string
}

interface Group {
  id: number
  title: string
}

interface Asked {
  offset?: number
  timeout?: number
  text?: string
  name?: string
  rich_message?: { markdown: string }
}

const no = (res: ServerResponse, error_code: number, description: string) =>
  res.writeHead(error_code).end(JSON.stringify({ ok: false, error_code, description }))

const from = ({ id, name, user }: Account) => ({
  id,
  is_bot: false,
  first_name: name,
  username: user,
})
const now = () => Math.floor(Date.now() / 1000)

/** The user, with whom the bots are paired. */
const kim = { id: 7, name: "Kim", user: "kim_7" }

/** One of the bots, and what it was told and said. */
function robot(bot: Account) {
  const updates: { update_id: number }[] = []
  const sent: string[] = []
  const waiting = new Set<() => void>()
  let refused: { code: number; description: string } | undefined
  /** It is told of something, by the number of that. */
  function comes(what: (id: number) => object) {
    const id = updates.length + 1
    updates.push({ update_id: id, ...what(id) })
    for (const go of waiting) go()
    waiting.clear()
    return id
  }
  async function answer(method: string, asked: Asked, res: ServerResponse) {
    const ok = (result: unknown) => void res.end(JSON.stringify({ ok: true, result }))
    const { offset = 0, timeout = 0, text, rich_message } = asked
    if (refused && method.startsWith("send")) return void no(res, refused.code, refused.description)
    switch (method) {
      case "getMe":
        return ok({
          id: bot.id,
          is_bot: true,
          first_name: bot.name,
          username: bot.user,
          can_read_all_group_messages: true,
        })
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
        return ok({ message_id: 1000 * bot.id + sent.length })
      default:
        return void no(res, 404, "Not Found")
    }
  }
  return {
    comes,
    answer,
    /** What the bot said. */
    sent,
    /** Kim writes to the bot, or somebody else who is given. What is from somebody was
     * theirs first, and is only forwarded. It returns the number of the message. */
    write(text: string, who: Account = kim, first?: string) {
      const date = now()
      const origin = first && {
        forward_origin: { type: "hidden_user", sender_user_name: first, date },
      }
      const chat = { id: who.id, type: "private" }
      return comes((message_id) => ({
        message: { message_id, date, from: from(who), chat, text, ...origin },
      }))
    },
    /** Kim changes a message, by its number. */
    edit(message_id: number, text: string) {
      const chat = { id: kim.id, type: "private" }
      const date = now()
      comes(() => ({
        edited_message: { message_id, date, edit_date: date, from: from(kim), chat, text },
      }))
    },
    /** The bot's messages are refused from now on, or taken again. */
    refuse(how?: typeof refused) {
      refused = how
    },
  }
}

/** Speaks as much of Telegram's Bot API as the core asks for, for one bot and those that
 * are added. */
export async function telegram(token: string, bot: Account) {
  const first = robot(bot)
  const bots = new Map([[token, first]])
  const server = createServer(async (req, res) => {
    const asked = (await json(req)) as Asked
    const [, whose, method] = req.url!.split("/")
    const one = bots.get(whose!.slice("bot".length))
    if (!one) return void no(res, 401, "Unauthorized")
    await one.answer(method!, asked, res)
  })
  server.listen(port, "127.0.0.1")
  await once(server, "listening")
  return {
    ...first,
    /** Another bot, for another agent. */
    add(other: string, its: Account) {
      const one = robot(its)
      bots.set(other, one)
      return one
    },
    /** Kim makes a group with bots in it, by their tokens. What it returns has somebody
     * say something there, and with the username of a bot in it that one is named. */
    group({ id, title }: Group, tokens: string[]) {
      const chat = { id, title, type: "supergroup" }
      const there = tokens.map((one) => bots.get(one)!)
      for (const one of there)
        one.comes(() => ({
          my_chat_member: {
            chat,
            from: from(kim),
            date: now(),
            old_chat_member: { status: "left" },
            new_chat_member: { status: "member" },
          },
        }))
      let message_id = 0
      return (who: Account, text: string) => {
        message_id += 1
        const message = {
          message_id,
          date: now(),
          from: from(who),
          chat,
          text,
          entities: [...text.matchAll(/@\w+/g)].map(({ 0: name, index: offset }) => ({
            type: "mention",
            offset,
            length: name.length,
          })),
        }
        for (const one of there) one.comes(() => ({ message }))
      }
    },
    close() {
      server.closeAllConnections()
      server.close()
    },
  }
}
