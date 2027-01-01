import { expect, test, vi } from "vitest"

// As both languages have it.
vi.mock("@/paraglide/runtime", () => ({ locales: ["en", "zh-Hans"] }))
vi.mock("@/paraglide/messages", () => ({
  m: {
    room_everyone: (_: object, { locale }: { locale: string }) =>
      locale === "en" ? "everyone" : "所有人",
  },
}))
const { beginning, begun, named } = await import("./mention")
type Person = import("./mention").Person

const person = (name: string): Person => ({ id: name, name })
const people = ["Bea", "Beatrix", "Ada Byron", "伏尔泰"].map(person)

/** Who is offered with the cursor at the end. */
const offered = (text: string, from: Person[]) => {
  const sign = begun(text, text.length)
  return sign ? beginning(sign.typed, from).map((p) => p.name) : []
}
const at = (text: string) => offered(text, people)

test("an @ finds the names that begin with what follows it", () => {
  expect(at("@")).toEqual(people.map((p) => p.name))
  expect(at("Ask @be")).toEqual(["Bea", "Beatrix"])
  expect(at("问问＠伏")).toEqual(["伏尔泰"])
  expect(at("@ada b")).toEqual(["Ada Byron"])
  // The cursor is before it.
  expect(begun("Well @bea", 4)).toBeUndefined()
  for (const text of ["bea@", "write to bea@be", "@5", "2 @ 3", "@Rousseau", "@Beat it"])
    expect(at(text)).toEqual([])
  // A block of code that is being written has no end yet.
  expect(at("```\n@be")).toEqual([])
})

/** Those a message is for, "*" for all, and nothing when it names nobody. */
const whom = (text: string) => {
  const { to, all } = named(text, people)
  return all ? ["*", ...to.map((p) => p.name)] : to.map((p) => p.name)
}

test("a message is for those it names, wherever it does", () => {
  expect(whom("@bea what?")).toEqual(["Bea"])
  expect(whom("@Beatrix, and")).toEqual(["Beatrix"])
  expect(whom("Ask @Ada Byron about it")).toEqual(["Ada Byron"])
  expect(whom("这个@伏尔泰你怎么看")).toEqual(["伏尔泰"])
  expect(whom("＠伏尔泰和@Bea，看一下 @bea")).toEqual(["伏尔泰", "Bea"])
  expect(whom("@everyone, lunch")).toEqual(["*"])
  // Whoever is named besides is one of all, and the page may speak another language.
  expect(whom("@Bea @所有人吃饭")).toEqual(["*"])
})

test("not every @ names somebody", () => {
  for (const text of [
    "",
    "Bea",
    "@",
    "bea@bea",
    "write to me@everyone",
    "@types/node",
    "@Beat it",
    "@Beatrixes",
    "@everyones",
    "@Ada",
    "2 @ 3",
    "`@Bea`",
    "```\n@Bea\n```",
    "> @Bea",
  ])
    expect(whom(text)).toEqual([])
})

const bare = (text: string) => named(text, people).bare
test("a message may be nothing but names", () => {
  for (const text of ["@Bea", " @Bea @Ada Byron ", "@Bea、@伏尔泰", "@everyone\n"])
    expect(bare(text)).toBe(true)
  for (const text of ["", "  ", "@Bea?", "@Bea see", "@types/node"]) expect(bare(text)).toBe(false)
})

test("a handle names as well as the name does", () => {
  const some = [{ id: "a", name: "小满", handle: "xiaoman" }, person("Xiaoman Li"), person("Bea")]
  expect(offered("@Xiao", some)).toEqual(["小满", "Xiaoman Li"])
  expect(offered("@小", some)).toEqual(["小满"])
  const to = (text: string) => named(text, some).to.map((p) => p.name)
  expect(to("@XIAOMAN，在吗")).toEqual(["小满"])
  expect(to("@小满在吗")).toEqual(["小满"])
  expect(to("@xiaoman li, are you?")).toEqual(["Xiaoman Li"])
  expect(to("@xiaomange")).toEqual([])
})
