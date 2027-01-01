import { create, type MessageInitShape } from "@bufbuild/protobuf"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { renderToStaticMarkup as html } from "react-dom/server"
import { expect, test, vi } from "vitest"

import {
  CodingRequestSchema,
  CodingStep_Kind as Kind,
  CodingStepSchema,
} from "@rpc/letterati/v1/coding_agents_pb"

vi.mock("@/files", () => ({}))
vi.mock("@/lib/coding", () => ({ api: {} }))
vi.mock("@/lib/turns", () => ({}))
vi.mock("@/lib/look", () => ({ locale: { get: () => "en", use: () => "en" } }))
vi.mock("@/lib/rooms", () => ({}))
vi.mock("@/room-link", () => ({}))
vi.mock("@/models", () => ({}))
const { Asks } = await import("./coding-asks")

const place = { directory: "/srv/site", said: () => undefined }
const input = '{"network":{"host":"example.org"}}'

/** The card of a request, and what is known of the step that has all of it. */
function card(init: MessageInitShape<typeof CodingRequestSchema>, whole?: typeof init) {
  const queries = new QueryClient()
  if (whole)
    queries.setQueryData(
      ["coding", "request", "r"],
      create(CodingStepSchema, { request: whole }).request,
    )
  const request = create(CodingRequestSchema, { id: "r", ...init })
  return html(
    <QueryClientProvider client={queries}>
      <Asks who={{ id: "codex", name: "Codex" }} request={request} more={0} place={place} />
    </QueryClientProvider>,
  )
}
const buttons = (page: string) =>
  [...page.matchAll(/<button[^>]*>(.*?)<\/button>/g)].map(([, text]) => text)

test("each kind is shown with what else a yes allows, before the buttons", () => {
  for (const kind of [Kind.COMMAND, Kind.EDIT, Kind.TOOL]) {
    const page = card({ kind, command: "curl", name: "fetch", input, scope: "curl …" })
    expect(page.indexOf("example.org")).toBeGreaterThan(0)
    expect(page.indexOf("example.org")).toBeLessThan(page.indexOf("<button"))
    expect(page).not.toContain("is missing here")
    expect(buttons(page)).toEqual(["Approve", "Approve in this room", "Refuse"])
  }
})

test("a command that is all that is allowed is not told twice", () => {
  const page = card({ kind: Kind.COMMAND, command: "curl it", scope: "curl it" })
  expect(page.split("curl it")).toHaveLength(2)
  expect(buttons(page)).toContain("Approve in this room")
})

test("where a part is missing, that comes first, and nothing is approved for the room", () => {
  for (const kind of [Kind.COMMAND, Kind.EDIT, Kind.TOOL]) {
    const page = card({ kind, command: "curl", name: "fetch", input, scope: "curl …", cut: true })
    const said = page.indexOf("is missing here")
    expect(said).toBeGreaterThan(0)
    expect(said).toBeLessThan(page.indexOf("<pre"))
    expect(page).toContain("example.org")
    expect(page).not.toContain("curl …")
    expect(buttons(page)).toEqual(["Approve", "Refuse"])
  }
})

test("nothing is approved before all there is of it is on the page", () => {
  const short = { kind: Kind.COMMAND, command: "curl…", scope: "curl …", step: 7n }
  expect(buttons(card(short))).toEqual([])
  const page = card(short, { kind: Kind.COMMAND, command: "curl to the end", input, cut: true })
  for (const part of ["curl to the end", "example.org", "is missing here"])
    expect(page).toContain(part)
  expect(buttons(page)).toEqual(["Approve", "Refuse"])
})
