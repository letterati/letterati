import { expect, test } from "vitest"

import { body } from "./skill"

test("what stands between the dashes is not part of the text", () => {
  expect(body("---\nname: a\ndescription: b\n---\n\n# How\n\nOne.\n\n---\n\nTwo.\n")).toBe(
    "# How\n\nOne.\n\n---\n\nTwo.",
  )
  expect(body("\uFEFF--- \r\nname: a\r\n---\t\r\nOne.\r\n")).toBe("One.")
  expect(body("---\nname: a\n---")).toBe("")
  expect(body("---\n---\nOne.")).toBe("One.")
})

test("a text without such lines, or cut off within them, stays", () => {
  expect(body("One.\n\n---\nTwo.\n---\n")).toBe("One.\n\n---\nTwo.\n---")
  expect(body("---\nname: a\ndescription: b")).toBe("---\nname: a\ndescription: b")
  expect(body("---\nname: a ---\nOne.")).toBe("---\nname: a ---\nOne.")
})
