import { m } from "@/paraglide/messages"
import { ListSkillsResponse_Problem as Problem } from "@rpc/letterati/v1/skills_pb"

/** What a SKILL.md says below the lines about itself, which the page shows as the
 * description. As the core reads it: they stand between two lines of three dashes. A
 * text that has no such lines, or is cut off within them, stays as it is. */
export const body = (text: string) =>
  text.replace(/^\uFEFF?---[ \t]*\r?\n(?:[^\n]*\n)*?---[ \t]*(?:\r?\n|$)/, "").trim()

/** Why the last look at an agent's Skills came to nothing. */
export function skillsProblem(of: Problem) {
  switch (of) {
    case Problem.AWAY:
      return m.skills_away()
    case Problem.LATE:
      return m.skills_late()
    case Problem.STORAGE:
      return m.skills_storage()
    case Problem.MACHINE:
      return m.skills_machine()
    default:
      return m.skills_failed()
  }
}
