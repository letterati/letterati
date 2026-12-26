// What Letterati puts into Pi for as long as a process of its own lives. Pi asks
// for nothing by itself, so this asks before a tool is used; and it tells what
// Pi's protocol has no words for. The driver writes it to a file with what is
// given in front of it, as `const given`:
//
//   mark          what our own messages are known by
//   directory     where it works
//   tools         the MCP server with the tools of the room: name, command, has
//   instructions  what the model is told besides Pi's own words
//
// It fails closed. Pi does not use a tool whose question threw an error, and
// does not start with an extension that cannot be loaded.
import { readFileSync, statSync } from "node:fs"
import { homedir } from "node:os"
import { resolve } from "node:path"

// A file larger than this is not read to show what changes in it.
const large = 1 << 20

export default function (pi) {
  // The versions before had no tools of MCP servers, and less than this needs. 127 is what a shell says when there is no such program.
  if (typeof pi.registerMcpServer !== "function") {
    console.error("This version of Pi is too old for Letterati. Update it with: pi update")
    process.exit(127)
  }

  const { mark, tools, instructions } = given
  const room = new Set((tools?.has ?? []).map((name) => `mcp__${tools.name}__${name}`))
  if (tools) {
    const [command, ...args] = tools.command
    // Another server of that name in the user's own files would take its place.
    // The description tells the two apart.
    pi.registerMcpServer(tools.name, { command, args, exposure: "direct", description: mark })
  }

  // Nothing is free until the driver says so.
  let free = false
  // The inputs that Pi has and has not begun with.
  let waiting = []

  // A status is not shown to anybody here, and the only thing an extension can
  // send at any time without being answered.
  const tell = (ctx, what) => ctx.ui.setStatus(mark, JSON.stringify(what))

  // How long the conversation is, as Pi counts it, and where Pi makes it shorter by
  // itself. It does not know the first right after it did.
  const measure = (ctx) => {
    const is = ctx.getContextUsage()
    if (!is) return
    const { enabled, reserveTokens, modelOverrides } = pi.getSettings().compaction ?? {}
    const reserve = modelOverrides?.[`${ctx.model?.provider}/${ctx.model?.id}`]?.reserveTokens ?? reserveTokens ?? 16384
    const limit = enabled === false ? 0 : is.contextWindow - reserve
    tell(ctx, { context: { tokens: Math.round(is.tokens ?? 0), window: is.contextWindow, limit } })
  }
  pi.on("turn_end", (_event, ctx) => measure(ctx))
  pi.on("session_compact", (_event, ctx) => measure(ctx))

  pi.on("session_start", (_event, ctx) => {
    free = false
    waiting = []
    const entries = ctx.sessionManager.getEntries()
    const messages = entries.filter((e) => e.type === "message").length
    const now = { model: ctx.model && `${ctx.model.provider}/${ctx.model.id}`, effort: pi.getThinkingLevel() }
    // A conversation goes on with the model it had last. What Pi would begin a
    // new one with is in its settings, or else is what this one began with.
    const settings = pi.getSettings()
    const first = entries.find((e) => e.type === "model_change")
    const own = { ...now }
    if (messages > 0) {
      if (settings.defaultProvider && settings.defaultModel) own.model = `${settings.defaultProvider}/${settings.defaultModel}`
      else if (first) own.model = `${first.provider}/${first.modelId}`
      own.effort =
        settings.defaultThinkingLevel ?? entries.find((e) => e.type === "thinking_level_change")?.thinkingLevel ?? now.effort
    }
    const session = ctx.sessionManager.getSessionId()
    tell(ctx, { hello: { session, messages, now, own, efforts: settings.modelThinkingLevels ?? {} } })
  })

  pi.on("before_agent_start", (event) => {
    if (instructions) event.systemPromptOptions.sections[mark] = instructions
  })

  // What the driver writes has a first line that is for here. Pi has no id for
  // an input and does not say which it begins with.
  pi.on("input", (event, ctx) => {
    if (event.source !== "rpc") {
      waiting.push({ text: event.text })
      return
    }
    const end = event.text.indexOf("\n")
    if (!event.text.startsWith(`${mark}:`) || end < 0) return
    const head = JSON.parse(event.text.slice(mark.length + 1, end))
    if ("free" in head) {
      free = head.free === true
      return { action: "handled" }
    }
    if (head.leave) {
      ctx.shutdown()
      return { action: "handled" }
    }
    const had = (e) => e.type === "custom" && e.customType === mark && e.data?.input === head.input
    if (ctx.sessionManager.getEntries().some(had)) {
      tell(ctx, { had: head.input })
      return { action: "handled" }
    }
    // At rest nothing else is on its way. Another extension may have taken what
    // was here before.
    if (!event.streamingBehavior) waiting = []
    const text = event.text.slice(end + 1)
    waiting.push({ id: head.input, text })
    return { action: "transform", text }
  })

  pi.on("message_start", ({ message }, ctx) => {
    if (message.role !== "user") return
    const text = typeof message.content === "string" ? message.content : message.content.map((c) => c.text ?? "").join("")
    // Another extension may have changed the text.
    const [it] = waiting.splice(Math.max(0, waiting.findIndex((w) => w.text === text)), 1)
    if (!it?.id) return
    pi.appendEntry(mark, { input: it.id }) // it stays with the conversation
    tell(ctx, { took: it.id })
  })

  pi.on("tool_call", async (event, ctx) => {
    const { toolCallId: call, toolName: name, input } = event
    const tool = pi.getAllTools().find((t) => t.name === name)
    // An extension can take the name of one of Pi's tools.
    const own = tool?.sourceInfo.source === "builtin" && tool.sourceInfo.path === `builtin:${name}`
    if (own && name === "write") tell(ctx, { call, text: input.content, old: before(input.path, ctx.cwd) })
    if (free) return
    if (own && ["read", "grep", "find", "ls"].includes(name)) return
    if (room.has(name) && tool?.sourceInfo.path === "builtin:mcp" && tool.namespace?.description === mark) return

    const said = await ctx.ui.input(mark, JSON.stringify({ call, name, own, input }), { signal: ctx.signal })
    const answer = JSON.parse(said ?? "{}")
    if (answer.ok !== true) return { block: true, reason: answer.why }
    // Whoever comes after this may not make something else of it.
    freeze(input)
  })
}

// before is what a file has that is to be written: null when there is none, and
// nothing when it cannot be shown.
function before(path, cwd) {
  try {
    const at = resolve(cwd, path.replace(/^~(?=\/|$)/, homedir()))
    const stat = statSync(at)
    return stat.isFile() && stat.size <= large ? readFileSync(at, "utf8") : undefined
  } catch (e) {
    return e.code === "ENOENT" ? null : undefined
  }
}

function freeze(value) {
  if (value === null || typeof value !== "object") return
  Object.values(value).forEach(freeze)
  Object.freeze(value)
}
