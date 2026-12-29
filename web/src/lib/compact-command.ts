/** What the user means by `/compact` in a room with a coding agent: the command, the
 * command with words behind it, which it does not take, or nothing but a message. */
export function compactCommand(text: string): "compact" | "extra" | undefined {
  const said = text.trim()
  if (said === "/compact") return "compact"
  return /^\/compact\s/.test(said) ? "extra" : undefined
}
