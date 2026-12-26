/** The last web address on a terminal. Programs cut a long one into lines as wide as the
 * terminal, so a full line goes on in the next. */
export function lastLink(text: string, columns: number): string | undefined {
  let all = ""
  for (const line of text.split("\n").slice(-200)) {
    const full = line.length >= columns - 1 && line.length <= columns && !/\s$/.test(line)
    all += line + (full ? "" : "\n")
  }
  return (all.match(/https:\/\/[^\s"'<>│]{20,}/g) ?? []).findLast((u) => URL.canParse(u))
}

/** Text as it goes to a terminal: without the line break at its end, which would run the
 * last line. */
export const asPasted = (text: string) => text.replaceAll("\r\n", "\n").replace(/\n+$/, "")

/** What a key sends with Ctrl, or the key itself when that is nothing. */
export function control(key: string) {
  const c = key.toUpperCase().charCodeAt(0)
  return key.length === 1 && c >= 64 && c < 96 ? String.fromCharCode(c & 31) : key
}
