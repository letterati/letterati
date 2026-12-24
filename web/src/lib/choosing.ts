/** Who is chosen once somebody is pressed, or nothing when that one cannot
 * come: a room has as many agents as one likes, or one coding agent and with
 * it one agent at most. Another coding agent takes the place of the first,
 * for there is only the one place; nobody else is taken away. */
export function choose(id: string, chosen: string[], programs: string[]): string[] | undefined {
  if (chosen.includes(id)) return chosen.filter((c) => c !== id)
  const agents = chosen.filter((c) => !programs.includes(c))
  if (programs.includes(id)) return agents.length > 1 ? undefined : [...agents, id]
  return agents.length > 0 && agents.length < chosen.length ? undefined : [...chosen, id]
}
