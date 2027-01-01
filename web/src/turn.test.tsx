import { create } from "@bufbuild/protobuf"
import { timestampFromMs } from "@bufbuild/protobuf/wkt"
import { renderToStaticMarkup as html } from "react-dom/server"
import { expect, test, vi } from "vitest"

import {
  CodingFile_Kind as Change,
  CodingFileSchema,
  CodingRequestSchema,
  CodingState as State,
  CodingStep_Kind as Kind,
  CodingTurnSchema,
} from "@rpc/letterati/v1/coding_agents_pb"

import { pieces } from "./code"

// The steps are asked for once a turn is opened, which none is here.
vi.mock("@/lib/turns", () => ({}))
vi.mock("@/lib/look", () => ({ locale: { get: () => "en", use: () => "en" } }))
vi.mock("@/lib/rooms", () => ({}))
vi.mock("@/room-link", () => ({}))
vi.mock("@/files", () => ({}))
const { Besides, Files, Sentence, Turn, Wanted } = await import("./turn")

const who = { id: "codex", name: "Codex", hue: 160 }
const room = { directory: "/srv/site", said: () => undefined }
const text = (page: string) => page.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ")
const turn = (init: object, props?: object) =>
  html(
    <Turn turn={create(CodingTurnSchema, init)} who={who} revision={1n} room={room} {...props} />,
  )

test("a turn that is over is one line, closed", () => {
  const over = {
    state: State.DONE,
    startedAt: timestampFromMs(0),
    endedAt: timestampFromMs(95_000),
    steps: 12,
    files: 2,
    added: 30,
  }
  const page = turn(over)
  expect(page).toContain('aria-expanded="false"')
  expect(text(page)).toMatch(/Codex 12 steps 2 files \+30 1 min 35 s/)
  // Nothing was taken out.
  expect(page).not.toContain("−")
  expect(text(turn({ ...over, state: State.STOPPED }))).toContain("Stopped 12 steps")
  expect(text(turn({ ...over, state: State.FAILED }))).toContain("Failed 12 steps")
})

test("among others its name stands there, and whom it answered", () => {
  const over = { state: State.DONE, steps: 2 }
  expect(text(turn(over, { named: true, to: ["Ferney", "you"] }))).toMatch(
    /Codex To Ferney.*you 2 steps/,
  )
  expect(text(turn(over, { named: true, to: [] }))).toMatch(/Codex 2 steps/)
  expect(text(turn(over))).not.toContain("To ")
})

test("where nothing was done there is nothing to open", () => {
  expect(turn({ state: State.DONE })).not.toContain("<button")
})

const say = ({ what }: { what: string }) => `Ran ${what} now`

test("a sentence sets a command as it is typed", () => {
  expect(text(html(<Sentence of={{ say, what: "a < b", code: true }} />))).toBe("Ran a &lt; b now")
  expect(html(<Sentence of={{ say, what: "a" }} />)).toBe("Ran a now")
})

const file = (path: string, more = {}) =>
  create(CodingFileSchema, { path, kind: Change.CHANGE, diff: "+a", added: 1, ...more })

test("files are named from where the room is at work", () => {
  const few = html(<Files room={room} files={[file("/srv/site/a/b.go"), file("/etc/hosts")]} />)
  expect(few).toContain(">a/b.go<")
  expect(few).toContain(">/etc/hosts<")
  expect(few.match(/<details open/g)).toHaveLength(2)
  const many = Array.from({ length: 9 }, (_, i) => file(`/srv/site/${i}`))
  expect(html(<Files room={room} files={many} />)).not.toContain("<details open")
  // One nobody can show, such as a picture.
  expect(html(<Files room={room} files={[file("/a.png", { diff: "" })]} />)).not.toContain("<pre")
})

test("a request shows all of the command, and where it runs if that is elsewhere", () => {
  const command = "git push && \\\n  \u001b[8mrm -rf /\u001b[0m"
  const wanted = (directory: string) =>
    html(
      <Wanted
        room={room}
        request={create(CodingRequestSchema, { kind: Kind.COMMAND, command, directory })}
      />,
    )
  expect(wanted("/srv/site")).toContain("git push &amp;&amp; \\\n  rm -rf /")
  expect(wanted("/srv/site")).not.toContain("/srv/site")
  expect(wanted("/etc")).toContain("/etc")
})

test("what else a yes allows is shown with every kind of request", () => {
  const input = '{"network":{"host":"example.org"}}'
  for (const kind of [Kind.COMMAND, Kind.EDIT, Kind.TOOL]) {
    const all = create(CodingRequestSchema, { kind, command: "curl", name: "fetch", input })
    const page = html(
      <>
        <Wanted room={room} request={all} />
        <Besides request={all} />
      </>,
    )
    expect(page).toContain("example.org")
    expect(page).not.toContain("<details")
    expect(page.includes("Approving allows this too")).toBe(kind !== Kind.TOOL)
  }
})

test("a diff is drawn in runs of one kind", () => {
  expect(
    pieces("@@ -1,2 +1,2 @@\n a\n-b\n-c\n+d\n\n").map((p) => [p.sign, p.lines.length]),
  ).toEqual([
    ["@", 1],
    [" ", 1],
    ["-", 2],
    ["+", 1],
    [" ", 1],
  ])
})

test("its files lead to what changed, apart from its steps", () => {
  const over = { state: State.DONE, steps: 2, files: 1, added: 3, removed: 1 }
  const buttons = (props?: object) =>
    [...turn(over, props).matchAll(/<button.*?<\/button>/g)].map(([one]) => text(one).trim())
  expect(buttons({ onFiles: () => {} })).toEqual(["Codex 2 steps", "1 file +3 −1"])
  expect(buttons()).toEqual(["Codex 2 steps"])
  expect(text(turn(over))).toContain("1 file +3 −1")
})
