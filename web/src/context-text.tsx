import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { Fragment, useMemo, useState } from "react"

import { Block } from "@/code"
import { brief, type Facts, headed, inline, type Part, type Value } from "@/lib/head"
import { plain, pretty } from "@/lib/plain"
import { languageOf } from "@/lib/script"
import { pressable } from "@/page"
import { m } from "@/paraglide/messages"
import { type ContextItem, RequestPart } from "@rpc/letterati/v1/contexts_pb"

/** Prose is read in lines of this length, however much room there is. */
const prose = "ui max-w-[46em] wrap-anywhere whitespace-pre-wrap"

/** Several of the same kind below each other. */
const apart = "grid grid-cols-[minmax(0,1fr)] gap-2 border-t pt-3 first:border-t-0 first:pt-0"

/** One text of a request, taken apart as far as it has parts. This is where one looks up
 * what a model was really sent: nothing in it is left out or put in other words, and it
 * can be had as it came. */
export function ContextText({
  part,
  text,
  calls,
  raw,
}: {
  part: RequestPart
  text: string
  /** How many calls it ends with. */
  calls: number
  raw: boolean
}) {
  if (raw) return <Block whole code={text} />
  switch (part) {
    case RequestPart.TOOLS:
      return <Tools text={text} />
    case RequestPart.STEP:
      return <Step text={text} calls={calls} />
    case RequestPart.RESULT:
      return <Result text={text} />
    default:
      return <Words text={text} />
  }
}

/** What is within the tags of a text stands below their names. */
function Words({ text }: { text: string }) {
  const told = headed(text)
  if (told.length === 0) return text && <p className={prose}>{plain(text)}</p>
  if (!told.every(({ head, facts = {} }) => exact(head) && exact(facts)))
    return <Block whole code={text} />
  return told.map(({ tag, head, facts, parts, words }, i) => (
    // oxlint-disable-next-line react/no-array-index-key -- they stay in their order
    <section key={i} className={apart}>
      {tag && <h3 className="code">{tag}</h3>}
      <Values of={head} />
      {facts && <Values of={facts} />}
      <Parts of={parts} />
      {words && <p className={prose}>{plain(words)}</p>}
    </section>
  ))
}

const Parts = ({ of }: { of: Part[] }) =>
  of.map(({ tag, of: head, parts, words }, i) => (
    <section
      // oxlint-disable-next-line react/no-array-index-key -- the same may be there twice
      key={i}
      className="grid grid-cols-[minmax(0,1fr)] gap-2 border-l pl-3.5"
    >
      <h4 className="code">{tag}</h4>
      <Values of={head} />
      <Parts of={parts} />
      {words &&
        (tag === "file" ? <Block whole code={words} /> : <p className={prose}>{plain(words)}</p>)}
    </section>
  ))

/** Whether JSON still says what it did once it was read: a very long number loses its last
 * digits. */
const exact = (value: Value): boolean =>
  typeof value === "number"
    ? !Number.isInteger(value) || Number.isSafeInteger(value)
    : value === null || typeof value !== "object" || Object.values(value).every(exact)

const object = (json: string): Facts | undefined => {
  if (!json.startsWith("{")) return
  try {
    const value = JSON.parse(json) as Facts
    return exact(value) ? value : undefined
  } catch {
    // It only looks like one.
  }
}

/** The first line of an answer to a call, and what stands below that. */
function answered(text: string): { facts?: Facts; rest: string } {
  const end = text.indexOf("\n")
  const facts = object(end < 0 ? text : text.slice(0, end))
  return facts && Object.keys(facts).length > 0
    ? { facts, rest: end < 0 ? "" : text.slice(end + 1) }
    : { rest: text }
}

const oneLine = (text: string) => plain(text).trim().replaceAll(/\s+/g, " ")

/** How an entry begins, in one line. */
export function glimpse(part: RequestPart, { text: passage, calls }: ContextItem) {
  if (!passage) return ""
  const { text, length } = passage
  if (part === RequestPart.RESULT) {
    const { facts, rest } = answered(text)
    return oneLine(facts ? [inline(facts), rest].filter(Boolean).join(" · ") : rest)
  }
  // Of a longer text only the beginning is here, and its calls are at the end.
  const did = part === RequestPart.STEP && !length ? callsIn(text, calls) : undefined
  return oneLine(
    did
      ? [did.thought, ...did.calls.map((c) => `${c.name} · ${inline(c.args)}`)].join(" ")
      : brief(text),
  )
}

/** The first line says what came of a call, and what was asked for stands below. */
function Result({ text }: { text: string }) {
  const { facts, rest } = answered(text)
  return (
    <>
      {facts && <Values of={facts} />}
      {rest && <Block whole code={rest} />}
    </>
  )
}

/** What the agent thought, and below that its calls, each in a line of its own. Nothing
 * where these cannot be told apart, as when a model wrote arguments that are no JSON. */
export function callsIn(text: string, count: number) {
  const lines = text.split("\n")
  const calls: { name: string; args: Facts }[] = []
  while (calls.length < count) {
    const line = lines.pop() ?? ""
    const at = line.indexOf(" ")
    const args = at > 0 ? object(line.slice(at + 1)) : undefined
    if (!args) return
    calls.unshift({ name: line.slice(0, at), args })
  }
  return { thought: lines.join("\n"), calls }
}

function Step({ text, calls: count }: { text: string; calls: number }) {
  const did = useMemo(() => callsIn(text, count), [text, count])
  if (!did) return <Block whole code={text} />
  return (
    <>
      {did.thought && <p className={prose}>{plain(did.thought)}</p>}
      {did.calls.map((call, i) => (
        // oxlint-disable-next-line react/no-array-index-key -- the same may be called twice
        <Call key={i} {...call} />
      ))}
    </>
  )
}

const Call = ({ name, args }: { name: string; args: Facts }) => (
  <section className={apart}>
    <h3 className="code">{plain(name)}</h3>
    <Values
      of={args}
      languageOf={(key, value) =>
        name === "run_command" && key === "command"
          ? languageOf(value)
          : name === "run_js" && key === "code"
            ? "typescript"
            : undefined
      }
    />
  </section>
)

/** Beside its name no line and no space of it would be lost. */
const fits = (text: string) => text.length <= 80 && !/[\n\t]| {2}|^ | $/.test(text)

/** A string has no quotation marks, unless it would pass for something else without. */
function written(value: Value) {
  if (typeof value === "string" && value !== "")
    try {
      JSON.parse(value)
    } catch {
      return value
    }
  return JSON.stringify(value)
}

/** All that an object has, as it is: what is short beside its name, and the rest below
 * that, with every line and space. Of a list of texts each has a place of its own. */
function Values({
  of,
  languageOf: language,
}: {
  of: Facts
  languageOf?(name: string, text: string): string | undefined
}) {
  const short: [name: string, value: string][] = []
  const long: { title: string; code: string; language?: string }[] = []
  for (const [name, value] of Object.entries(of)) {
    const title = plain(name)
    if (typeof value === "string") {
      if (fits(value)) short.push([title, written(value)])
      else long.push({ title, code: value, language: language?.(name, value) })
    } else if (
      Array.isArray(value) &&
      value.some((v) => typeof v === "string" && !fits(v)) &&
      value.every((v) => typeof v === "string")
    ) {
      for (const [i, code] of value.entries())
        long.push({ title: `${title} ${i + 1}/${value.length}`, code })
    } else {
      const json = JSON.stringify(value)
      if (json.length <= 80) short.push([title, json])
      else long.push({ title, code: JSON.stringify(value, null, 2), language: "json" })
    }
  }
  return (
    <>
      {short.length > 0 && (
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-4 gap-y-1">
          {short.map(([name, value]) => (
            <Fragment key={name}>
              <dt className="label text-muted-foreground">{name}</dt>
              <dd className="code min-w-0 wrap-anywhere whitespace-pre-wrap">{plain(value)}</dd>
            </Fragment>
          ))}
        </dl>
      )}
      {long.map((one) => (
        <Block key={one.title} whole {...one} />
      ))}
    </>
  )
}

/** As the core writes them down. */
interface Tool {
  Name: string
  Description: string
  Parameters: Value
}

/** The tools by their names. All of them together are the longest text there is. */
function Tools({ text }: { text: string }) {
  const tools = useMemo(() => {
    try {
      const all = JSON.parse(text) as Tool[]
      return all.every((t) => typeof t.Name === "string") ? all : undefined
    } catch {
      return undefined
    }
  }, [text])
  if (!tools) return <Block whole code={pretty(text)} language="json" />
  return (
    <div className="-mx-4.5 -my-3.5">
      {tools.map((tool) => (
        <OneTool key={tool.Name} of={tool} />
      ))}
    </div>
  )
}

function OneTool({
  of: { Name: name, Description: description, Parameters: parameters },
}: {
  of: Tool
}) {
  const [open, setOpen] = useState(false)
  return (
    <div className="border-b">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={cn(
          pressable,
          "ui flex min-h-9 w-full items-center gap-2 px-4.5 py-1.5 text-left pointer-coarse:min-h-11",
        )}
      >
        <ChevronRight
          className={cn("size-4 shrink-0 text-muted-foreground", open && "rotate-90")}
        />
        <code className="code shrink-0">{plain(name)}</code>
        <span className="min-w-0 flex-1 truncate text-muted-foreground">
          {!open && plain(description)}
        </span>
      </button>
      {open && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 pr-4.5 pb-4 pl-10.5">
          <p className={prose}>{plain(description)}</p>
          <Block
            whole
            title={m.contexts_tool_parameters()}
            code={JSON.stringify(parameters, null, 2)}
            language="json"
          />
        </div>
      )}
    </div>
  )
}
