/** The user's words without what they quote, as long as they were: who is named in that was
 * named by somebody else. */
export const unquoted = (text: string) =>
  text.replaceAll(/^>(?: .*)?$/gm, (line) => " ".repeat(line.length))

/** Some lines that the user wrote, or one that begins with a sign: of a quote, or of an item
 * of a list. */
export interface Lines {
  text: string
  /** The sign with the spaces around it, which the text is without. */
  sign?: string
  quoted?: boolean
}

/** What the user wrote, divided so that each line with a sign can be set by itself. Nothing is
 * taken out, neither the signs nor an empty line: what they typed is what they see, and these
 * signs alone are read in it, for how the line looks. */
export function signed(text: string) {
  const all: Lines[] = []
  for (const line of text.split("\n")) {
    const sign = /^(?:>(?: |$)|\s*(?:[-*+]|\d{1,3}[.)])\s+(?=\S))/.exec(line)?.[0]
    const last = all.at(-1)
    if (sign) all.push({ sign, text: line.slice(sign.length), quoted: sign.startsWith(">") })
    else if (last && !last.sign) last.text += `\n${line}`
    else all.push({ text: line })
  }
  return all
}
