import { expect, test } from "vitest"

import { answered, clicked, type Held, heard, refused, shown, type Side } from "./reactions"

const user = (...emoji: string[]): Side => ({ agentId: "", emoji })
const agent = (...emoji: string[]): Side => ({ agentId: "f", emoji })
const on = (id: number, emoji: string) => ({ id, emoji, on: true })
const off = (id: number, emoji: string) => ({ id, emoji, on: false })

/** What the user sees after each of the steps. */
function follow(...steps: ((held?: Held) => Held)[]) {
  const seen: Side[][] = []
  let held: Held | undefined
  for (const step of steps) {
    held = step(held)
    seen.push(shown(held))
  }
  return seen
}

test("a custom emoji is the same whatever it stands for, and is seen before the answer", () => {
  const told = '<emoji id="7">😽</emoji>'
  const picture = { id: "f", small: true }
  const held = clicked(undefined, { ...on(1, '<emoji id="7"></emoji>'), picture })
  expect(shown(held)).toEqual([{ ...user('<emoji id="7"></emoji>'), files: [picture] }])
  expect(
    shown(clicked(heard(undefined, [user(told)], 1n), off(2, '<emoji id="7"></emoji>'))),
  ).toEqual([])
})

test.each<[string, ((held?: Held) => Held)[], Side[][]]>([
  [
    "the stream tells of a click before the answer comes",
    [
      (h) => clicked(h, on(1, "👍")),
      (h) => heard(h, [user("👍")], 7n),
      (h) => answered(h!, 1, [user("👍")], 7n),
    ],
    [[user("👍")], [user("👍")], [user("👍")]],
  ],
  [
    "an answer that is older than what the stream told takes nothing back",
    [
      (h) => clicked(h, on(1, "👍")),
      (h) => heard(h, [user("👍"), agent("🎉")], 9n),
      (h) => answered(h!, 1, [user("👍")], 7n),
    ],
    [[user("👍")], [agent("🎉"), user("👍")], [agent("🎉"), user("👍")]],
  ],
  [
    "the stream tells late of what an answer had already",
    [
      (h) => clicked(h, on(1, "👍")),
      (h) => clicked(h, on(2, "🎉")),
      (h) => answered(h!, 1, [user("👍")], 7n),
      (h) => answered(h!, 2, [user("👍", "🎉")], 8n),
      (h) => heard(h, [user("👍")], 7n),
    ],
    [[user("👍")], [user("👍", "🎉")], [user("👍", "🎉")], [user("👍", "🎉")], [user("👍", "🎉")]],
  ],
  [
    "taken off again at once, it does not come back with the answer to the first click",
    [
      (h) => clicked(h, on(1, "👍")),
      (h) => clicked(h, off(2, "👍")),
      (h) => heard(h, [user("👍")], 7n),
      (h) => answered(h!, 1, [user("👍")], 7n),
      (h) => answered(h!, 2, [], 8n),
    ],
    [[user("👍")], [], [], [], []],
  ],
  [
    "one that fails is taken off, and what others did meanwhile stays",
    [
      (h) => heard(h, [user("👍")], 3n),
      (h) => clicked(h, on(1, "🎉")),
      (h) => heard(h, [agent("👀"), user("👍")], 5n),
      (h) => refused(h!, 1),
    ],
    [[user("👍")], [user("👍", "🎉")], [agent("👀"), user("👍", "🎉")], [agent("👀"), user("👍")]],
  ],
  [
    "one written without its selector is the same, and is not there twice",
    [
      (h) => heard(h, [user("❤")], 3n),
      (h) => clicked(h, on(1, "❤️")),
      (h) => clicked(h, off(2, "❤️")),
    ],
    [[user("❤")], [user("❤")], []],
  ],
])("%s", (_, steps, seen) => {
  expect(follow(...steps)).toEqual(seen)
})
