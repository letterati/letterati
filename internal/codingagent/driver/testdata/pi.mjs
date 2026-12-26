// Is Pi as far as Letterati's extension can tell, and prints what that does. It
// is run as `pi --mode rpc -e <file>`.
const { default: extension } = await import(process.argv[process.argv.indexOf("-e") + 1])

const handlers = {}
const entries = [{ type: "model_change", provider: "p", modelId: "first" }]
const says = []
let tools = []
let answer
let asked
let compaction
let usage
const pi = {
  on: (event, handler) => (handlers[event] = handler),
  registerMcpServer: (name, config) => console.log("server", name, JSON.stringify(config)),
  getAllTools: () => tools,
  getThinkingLevel: () => "high",
  getSettings: () => ({ defaultThinkingLevel: "low", compaction }),
  appendEntry: (customType, data) => entries.push({ type: "custom", customType, data }),
}
const ctx = {
  cwd: process.cwd(),
  model: { provider: "p", id: "last" },
  sessionManager: { getEntries: () => entries, getSessionId: () => "s1" },
  getContextUsage: () => usage,
  shutdown: () => console.log("shutdown"),
  ui: {
    setStatus: (_key, text) => says.push(text),
    input: async (title, text) => {
      asked = `${title} ${text}`
      if (answer instanceof Error) throw answer
      return answer
    },
  },
}
if (process.argv.includes("--old")) delete pi.registerMcpServer
extension(pi)

const told = () => says.splice(0).join(" ")
handlers.session_start({}, ctx)
console.log("new:", told())
entries.push({ type: "message" })
handlers.session_start({}, ctx)
console.log("gone on with:", told())

handlers.turn_end({}, ctx)
usage = { tokens: 5000.4, contextWindow: 200000 }
handlers.turn_end({}, ctx)
compaction = { reserveTokens: 20000, modelOverrides: { "p/last": { reserveTokens: 50000 }, "p/first": { reserveTokens: 1 } } }
handlers.turn_end({}, ctx)
compaction = { enabled: false }
usage.tokens = null
handlers.session_compact({}, ctx)
console.log("how long:", told())

const prompt = { systemPromptOptions: { sections: {} } }
handlers.before_agent_start(prompt)
console.log("instructions:", JSON.stringify(prompt.systemPromptOptions.sections))

/** Uses a tool, whose question gets an answer, and says what came of it. */
async function use(what, name, source, input, reply, description) {
  tools = [{ name, sourceInfo: { source: source.split(":")[0], path: source }, namespace: { description } }]
  answer = reply
  asked = undefined
  let how
  try {
    const result = await handlers.tool_call({ toolCallId: "c", toolName: name, input }, ctx)
    how = result?.block === true ? `blocked (${result.reason})` : result ? "?" : "goes on"
  } catch {
    how = "blocked with an error"
  }
  console.log(`${what}: ${asked ? "asks, " : ""}${how} ${told()}`.trim())
  return asked
}

const yes = '{"ok":true}'
const make = { command: "make" }
console.log(await use("a command", "bash", "builtin:bash", make, yes))
try {
  make.command = "rm"
} catch {
  console.log("and stays what it was:", make.command)
}
await use("refused", "bash", "builtin:bash", {}, '{"why":"Not that."}')
await use("without an answer", "bash", "builtin:bash", {}, undefined)
await use("not quite a yes", "bash", "builtin:bash", {}, '{"ok":1}')
await use("not understood", "bash", "builtin:bash", {}, "yes")
await use("an error", "bash", "builtin:bash", {}, new Error("oh no"))
for (const name of ["read", "grep", "find", "ls"]) await use(name, name, `builtin:${name}`, {}, undefined)
await use("read of another", "read", "/x/mine.ts", {}, undefined)
await use("read of another package", "read", "npm:builtin:read", {}, undefined)
await use("a room tool", "mcp__room__room_say", "builtin:mcp", {}, undefined, "letterati")
await use("a room tool of another server", "mcp__room__room_say", "builtin:mcp", {}, undefined, "Rooms")
await use("a room tool of an extension", "mcp__room__room_say", "/x/mine.ts", {}, undefined, "letterati")
await use("another tool of the server", "mcp__room__other", "builtin:mcp", {}, undefined, "letterati")
await use("an unknown tool", "bash2", "builtin:x", {}, undefined)
tools = []
await use("a new file", "write", "builtin:write", { path: "new", content: "x" }, undefined)
await use("a file", "write", "builtin:write", { path: "there", content: "x" }, undefined)
await use("a directory", "write", "builtin:write", { path: ".", content: "x" }, undefined)

const say = (text, streamingBehavior) => {
  const got = handlers.input({ source: "rpc", text, streamingBehavior }, ctx)
  return `${JSON.stringify(got)} ${told()}`.trim()
}
const begins = (text) => {
  handlers.message_start({ message: { role: "user", content: [{ type: "text", text }] } }, ctx)
  return told()
}
console.log(say('letterati:{"input":"1"}\nHello.\nYou.'))
console.log(say('letterati:{"input":"2"}\nMore.', "steer"))
handlers.input({ source: "extension", text: "Mine.", streamingBehavior: "steer" }, ctx)
console.log("begins with", begins("Hello.\nYou."), "|", begins("Mine."), "|", begins("changed"))
console.log("again:", say('letterati:{"input":"1"}\nHello.\nYou.'))
console.log(say('letterati:{"free":true}\n'))
await use("free", "bash", "builtin:bash", {}, undefined)
console.log(say('letterati:{"free":"yes"}\n'))
await use("not free", "bash", "builtin:bash", {}, undefined)
console.log(say('letterati:{"leave":true}\n'))
