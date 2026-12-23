/** What a terminal takes for colours and moves of the cursor, whole; then every
 * other character that is not written: controls, and those that turn the
 * direction of the text around, so that a command could read otherwise than it
 * runs. Lines and tabs stay. */
const unseen =
  // oxlint-disable-next-line no-control-regex -- they are what it looks for
  /\u001b(?:\[[0-?]*[ -/]*[@-~]|\][^\u0007\u001b]*(?:\u0007|\u001b\\)?|[@-Z\\-_])|[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/g

/** The words of a stranger, as a program printed or sent them. */
export const plain = (text: string) => text.replace(unseen, "")

/** The first line that says something. */
export const firstLine = (text: string) => {
  const from = plain(text).trimStart()
  const end = from.indexOf("\n")
  return end < 0 ? from : from.slice(0, end)
}

/** JSON as one reads it, or as it came when it is none. */
export function pretty(json: string) {
  try {
    return JSON.stringify(JSON.parse(json), null, 2)
  } catch {
    return json
  }
}
