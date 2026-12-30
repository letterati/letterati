import { timestampFromMs } from "@bufbuild/protobuf/wkt"
import { expect, test, vi } from "vitest"

// Neither a browser nor a core is here.
vi.mock("./coding", () => ({}))
vi.mock("./models", () => ({}))
const { againAt } = await import("./quota")

const now = Date.UTC(2027, 0, 18, 9)
const hour = 3_600_000
const quota = (group: string, used: number, hours?: number) => ({
  group,
  used,
  resetsAt: hours === undefined ? undefined : timestampFromMs(now + hours * hour),
})
const again = (model: string, ...quotas: ReturnType<typeof quota>[]) => {
  const at = againAt(quotas, model, now)
  return at && (at - now) / hour
}

test("a time is only named when there is some of the quota again then", () => {
  expect(again("", quota("", 100, 3), quota("", 90, 50))).toBe(3)
  expect(again("", quota("", 100, 3), quota("", 100, 50))).toBe(50)
  expect(again("", quota("", 100, 3), quota("", 100))).toBeUndefined()
  expect(again("", quota("", 100, -1))).toBeUndefined()
  expect(again("", quota("", 60, 3))).toBeUndefined()
  // What other models have used up does not matter to this one.
  const groups = [quota("Gemini Models", 100, 3), quota("Claude and GPT models", 100, 50)]
  expect(again("gemini-3-pro", ...groups)).toBe(3)
  expect(again("claude-opus-5-6", ...groups)).toBe(50)
  expect(again("", ...groups)).toBeUndefined()
})
