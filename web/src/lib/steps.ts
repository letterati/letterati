import { timestampMs } from "@bufbuild/protobuf/wkt"

import { m } from "@/paraglide/messages"
import {
  type CodingFile,
  CodingFile_Kind as Change,
  type CodingRequest,
  CodingRequest_State as Asked,
  CodingState as State,
  type CodingStep,
  CodingStep_Kind as Kind,
  type CodingTask,
  type CodingTurn,
} from "@rpc/letterati/v1/coding_agents_pb"
import type { StepPlace } from "@rpc/letterati/v1/workplace_pb"

import { last, within } from "./path"
import { firstLine, plain } from "./plain"

/** What a step is, in the fewest true words. `what` is what it was done with,
 * to stand in the place of its own in the sentence; without it the sentence
 * stands for itself. */
export interface Words {
  say(inputs: { what: string }): string
  what?: string
  /** It is a command, a file or something else to be read letter by letter. */
  code?: boolean
}

/** What was said to it while it worked. */
export interface Heard {
  text: string
  /** The agent who said it; nobody when it was the user. */
  by?: string
}

type Of = Pick<CodingRequest, "kind" | "command" | "files" | "name">

/** What was asked for: a command, changes to files, or a tool. */
export function asked({ kind, command, files, name }: Of): Pick<Words, "what" | "code"> {
  if (kind === Kind.COMMAND) return { what: firstLine(command), code: true }
  if (kind === Kind.EDIT)
    return files.length === 1
      ? { what: last(plain(files[0]!.path)), code: true }
      : { what: m.step_files({ count: files.length }) }
  return { what: plain(name), code: true }
}

const answers = {
  [Asked.UNSPECIFIED]: m.step_asks,
  [Asked.WAITING]: m.step_asks,
  [Asked.APPROVED]: m.step_approved,
  [Asked.APPROVED_ROOM]: m.step_approved_room,
  [Asked.DENIED]: m.step_denied,
  [Asked.GONE]: m.step_gone,
}

const looks: [RegExp, (typeof m)["step_read"], (typeof m)["step_read"]][] = [
  [/^(read|view|open)/i, m.step_reading, m.step_read],
  [/^(grep|search)/i, m.step_searching, m.step_searched],
  [/^(glob|find)/i, m.step_finding, m.step_found],
  [/^(ls|list)/i, m.step_listing, m.step_listed],
]

/** What the core's own tools do, whose names nobody has to know. */
const inRoom = new Map([
  ["room_say", [m.step_room_saying, m.step_room_said]],
  ["room_history", [m.step_room_reading, m.step_room_read]],
])

/** `heard` is what was said, where that is what the step is about, and
 * `directory` where the work is done: what is in there goes without it. */
export function words(step: CodingStep, directory = "", heard?: Heard): Words {
  const now = step.state === State.RUNNING
  const name = plain(step.name)
  const detail = firstLine(step.detail)
  switch (step.kind) {
    case Kind.COMMAND:
      return {
        say: now ? m.step_running : m.step_ran,
        what: firstLine(step.command),
        code: true,
      }
    case Kind.EDIT: {
      const [file] = step.files
      if (step.files.length !== 1)
        return {
          say: now ? m.step_changing : m.step_changed,
          what: m.step_files({ count: step.files.length }),
        }
      return { say: edited(file!, now), what: last(plain(file!.path)), code: true }
    }
    case Kind.LOOK: {
      const [, doing, did] = looks.find(([it]) => it.test(name)) ?? []
      if (!doing || !did || !detail) return tool([name, detail].filter(Boolean).join(" "), now)
      const what = directory ? detail.replaceAll(`${directory}/`, "") : detail
      if (step.pictures.length > 0) return { say: m.step_saw, what, code: true }
      return { say: now ? doing : did, what, code: true }
    }
    case Kind.WEB: {
      if (!detail) return { say: now ? m.step_web_now : m.step_web }
      const page = /^https?:/.test(detail)
      const say = page
        ? now
          ? m.step_reading
          : m.step_read
        : now
          ? m.step_web_searching
          : m.step_web_searched
      return { say, what: detail, code: page }
    }
    case Kind.AGENT:
      return { say: m.step_agent, what: name || firstLine(step.text) }
    case Kind.PLAN:
      return {
        say: () =>
          m.step_plan({
            done: step.plan.filter((p) => p.state === 3).length,
            count: step.plan.length,
          }),
      }
    case Kind.COMPACT:
      return { say: now ? m.step_compacting : m.step_compacted }
    case Kind.HEARD:
      if (!heard) return { say: m.step_heard_some }
      return {
        say: ({ what }) =>
          heard.by ? m.step_heard_by({ name: heard.by, what }) : m.step_heard({ what }),
        what: firstLine(heard.text),
      }
    case Kind.ASKED: {
      const { request } = step
      if (!request) return { say: m.step_asked }
      return { say: answers[request.state], ...asked(request) }
    }
    case Kind.THOUGHT:
      return { say: m.step_thought, what: thoughtLine(step.text, now) }
    case Kind.WORDS:
    case Kind.NOTICE:
      return { say: ({ what }) => what, what: bare(step.text) }
    default: {
      const [doing, did] = inRoom.get(name) ?? []
      return doing && did ? { say: now ? doing : did } : tool(name, now)
    }
  }
}

const tool = (name: string, now: boolean): Words => ({
  say: now ? m.step_using : m.step_used,
  what: name,
  code: true,
})

const edited = ({ kind }: CodingFile, now: boolean) =>
  now
    ? m.step_changing
    : ({ [Change.CREATE]: m.step_created, [Change.DELETE]: m.step_deleted }[kind as number] ??
      m.step_changed)

/** Removes inline emphasis and code marks from a single heading line. */
const stripMarks = (line: string) =>
  line.replace(/^(?:#{1,6}|[-*+>]|\d+[.)])\s+/, "").replace(/(\*\*|__|`)(.+?)\1/g, "$2")

/** The first line of an article without its marks: one line has no headings. */
const bare = (text: string) => stripMarks(firstLine(text))

/** While a thought streams, show its latest section heading so the status bar tracks
 * progress through multi-part reasoning summaries; fall back to the opening line. */
function thoughtLine(text: string, running: boolean) {
  if (running) {
    const lines = plain(text).split("\n")
    for (let i = lines.length - 1; i >= 0; i--) {
      const s = lines[i]!.trim()
      if (!s) continue
      const heading = /^#{1,6}\s+(.+)$/.exec(s)
      if (heading) return stripMarks(heading[1]!)
      const bold = /^\*\*(.+?)\*\*[:：]?$/.exec(s)
      if (bold) return stripMarks(bold[1]!)
    }
  }
  return bare(text)
}

/** How it ended, in a word; nothing when it went well or goes on. */
export function outcome({ kind, state, exitCode }: CodingStep) {
  if (kind === Kind.COMMAND && exitCode && state !== State.STOPPED)
    return m.space_log_code({ code: exitCode })
  return {
    [State.FAILED as number]: m.step_failed(),
    [State.STOPPED]: m.space_log_stopped(),
    [State.UNANSWERED]: m.step_unanswered(),
  }[state]
}

/** How many seconds it took, once it is over. */
export function took({ startedAt, endedAt }: Pick<CodingTurn, "startedAt" | "endedAt">) {
  if (!startedAt || !endedAt) return undefined
  return Math.max(0, Math.round((timestampMs(endedAt) - timestampMs(startedAt)) / 1000))
}

const folds: Partial<Record<Kind, (inputs: { count: number }) => string>> = {
  [Kind.COMMAND]: m.steps_commands,
  [Kind.EDIT]: m.steps_edits,
  [Kind.LOOK]: m.steps_looks,
  [Kind.WEB]: m.steps_web,
  [Kind.TOOL]: m.steps_tools,
  [Kind.THOUGHT]: m.steps_thoughts,
}

export type Run = { steps: CodingStep[]; fold?: string }

/** The steps as they are listed: more than four of one kind in a row that are
 * over make one line. What it looked at stays to be seen. */
export function runs(steps: CodingStep[]): Run[] {
  const all: Run[] = []
  let from = 0
  for (let i = 1; i <= steps.length; i++) {
    const [first, next] = [steps[from]!, steps[i]]
    const say = first.pictures.length > 0 ? undefined : folds[first.kind]
    if (
      next &&
      say &&
      next.kind === first.kind &&
      over(next) &&
      over(first) &&
      !next.pictures.length
    )
      continue
    const row = steps.slice(from, i)
    if (say && row.length > 4) all.push({ steps: row, fold: say({ count: row.length }) })
    else all.push(...row.map((step) => ({ steps: [step] })))
    from = i
  }
  return all
}

const over = ({ state }: CodingStep) => state !== State.RUNNING

/** What it did after it had said something, up to where it said something again. */
export interface Part {
  words?: CodingStep
  steps: CodingStep[]
}

/** The steps of a turn by what it said on the way, which tells what they were for. */
export function parts(steps: CodingStep[]) {
  const all: Part[] = []
  for (const step of steps)
    if (step.kind === Kind.WORDS) all.push({ words: step, steps: [] })
    else if (all.length > 0) all.at(-1)!.steps.push(step)
    else all.push({ steps: [step] })
  return all
}

/** What a step is known by, before and after the core has given it an id. */
export const keyOf = ({ id, key }: Pick<CodingStep, "id" | "key">) => key || String(id)

/** There is nothing to see of these but what the line says. */
export const flat = new Set([Kind.COMPACT, Kind.HEARD])

/** What it is at, and while it is between two steps, the one that is over. What it only
 * waits for comes after what it does itself. */
export function current(steps: CodingStep[]) {
  const seen = steps.filter((s) => !flat.has(s.kind))
  const now = seen.filter((s) => s.state === State.RUNNING)
  return now.findLast((s) => s.kind !== Kind.AGENT) ?? now.at(-1) ?? seen.at(-1)
}

const made = new Set([Kind.COMMAND, Kind.EDIT, Kind.TOOL])

/** What one sees first of a turn that is over: the last thing it did that has something to
 * show for it, such as the tests at its end. */
export const final = (steps: CodingStep[]) =>
  steps.findLast((s) => made.has(s.kind) || s.pictures.length > 0) ?? current(steps)

/** What each subagent did, by the step it is, and what was done without one. */
export const byParent = (steps: CodingStep[]) => Map.groupBy(steps, (s) => s.parent)

/** Where a step is in the conversation of its room. */
export type StepAt = Pick<StepPlace, "turnId" | "stepId">

/** The step of the coding agent's own in which another was done: itself, or the
 * subagent that did it or sent out whoever did. */
export function outermost(steps: CodingStep[], id: bigint) {
  const byId = new Map(steps.map((s) => [s.id, s]))
  let step = byId.get(id)
  while (step?.parent) step = byId.get(step.parent)
  return step
}

/** How many there are without what the user had to do with, as the core counts them. */
export const counted = (steps: CodingStep[]) =>
  steps.filter(({ kind }) => kind !== Kind.HEARD && kind !== Kind.ASKED).length

/** What a subagent was sent out to do, in one line. */
export const taskOf = ({ name, text }: CodingStep) =>
  plain(name) || firstLine(text) || m.task_agent()

/** What goes on, each under the subagent that began it, if that is still at work. */
export function nested(tasks: CodingTask[]) {
  const begun = Map.groupBy(tasks, ({ step }) =>
    tasks.some((t) => t.step!.id === step!.parent) ? step!.parent : 0n,
  )
  const under = (parent: bigint, depth: number): { task: CodingTask; depth: number }[] =>
    (begun.get(parent) ?? []).flatMap((task) => [
      { task, depth },
      ...under(task.step!.id, depth + 1),
    ])
  return under(0n, 0)
}

/** A file that was edited in a turn. */
export interface EditedIn {
  /** From where the work is done, if it is in there. */
  path: string
  /** What the steps call it. */
  names: string[]
  kind: Change
  added: number
  removed: number
  /** Those in which it was, the first one first. */
  steps: CodingStep[]
}

/** What was edited in a turn, by the coding agent or by its subagents, each file once. What
 * did not come about has changed nothing. */
export function editsOf(steps: CodingStep[], directory: string) {
  const all = new Map<string, EditedIn>()
  for (const step of steps) {
    if (step.kind !== Kind.EDIT || step.state !== State.DONE) continue
    for (const { path: name, kind, added, removed } of step.files) {
      const path = within(directory, name)
      const was = all.get(path)
      all.set(path, {
        path,
        names: [...new Set([...(was?.names ?? []), name])],
        // Made and changed in the same turn, it is new; gone in the end, it is gone.
        kind: kind === Change.DELETE || !was ? kind : was.kind,
        added: (was?.added ?? 0) + added,
        removed: (was?.removed ?? 0) + removed,
        steps: was?.steps.at(-1) === step ? was.steps : [...(was?.steps ?? []), step],
      })
    }
  }
  return [...all.values()]
}
