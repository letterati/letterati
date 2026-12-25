import { Code, ConnectError } from "@connectrpc/connect"
import { afterEach, expect, test, vi } from "vitest"

vi.mock("./core", () => ({ transport: {} }))
const { clock, hear, insert, refused, unheard } = await import("./speech")

afterEach(() => vi.unstubAllGlobals())

const put = (text: string, words: string) => {
  const place = text.indexOf("|")
  const { text: now, place: at } = insert(text.replace("|", ""), place, words)
  return `${now.slice(0, at)}|${now.slice(at)}`
}

const answers = (status: number, body: unknown) =>
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json(body, { status })),
  )

const why = (name: string) => refused(new DOMException("", name)).text

test("words come in where the cursor is, and what is there stays", () => {
  expect(put("|", "It rains.")).toBe("It rains.|")
  expect(put("Look.|", "It rains.")).toBe("Look. It rains.|")
  expect(put("Look.\n|", "It rains.")).toBe("Look.\nIt rains.|")
  expect(put("One |two", "and")).toBe("One and| two")
  expect(put("One|, two", "and")).toBe("One and|, two")
  expect(put("你看，|别出门", "下雨了。")).toBe("你看，下雨了。|别出门")
  expect(put("用 Go|写", "和 SQL")).toBe("用 Go和 SQL|写")
})

test("a length of time", () => {
  expect([0, 9.9, 61, 300].map(clock)).toEqual(["0:00", "0:09", "1:01", "5:00"])
})

test("what the core answers with", async () => {
  answers(200, { text: " It rains. ", more: 1 })
  expect(await hear(new Blob(["a"]), ["x", "y"])).toBe("It rains.")
  expect(fetch).toHaveBeenCalledWith("/files/hear?around=x&around=y", expect.anything())

  answers(429, { code: "resource_exhausted", message: "too long" })
  const long = await hear(new Blob(["a"]), []).catch((error: unknown) => error)
  expect(ConnectError.from(long).code).toBe(Code.ResourceExhausted)
  expect(unheard(long)).toEqual({ text: "This is too long to be transcribed.", again: false })
})

test("whether it is worth trying the same recording again", () => {
  expect(unheard(new TypeError("Failed to fetch")).again).toBe(true)
  expect(unheard(new ConnectError("?", Code.InvalidArgument)).again).toBe(false)
})

test("why the browser does not record", () => {
  expect(new Set(["NotAllowedError", "NotFoundError", "NotReadableError"].map(why)).size).toBe(3)
})
