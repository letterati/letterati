import { execFileSync } from "node:child_process"
import { readFileSync } from "node:fs"

/** The machine `mise run test-ssh` starts. */
const machine = "letterati-test-ssh"
const root = (script: string, input?: Buffer) =>
  execFileSync("docker", ["exec", "-i", machine, "sh", "-c", script], { encoding: "utf8", input })

/**
 * Puts coding agents on the test machine for one user there, where the
 * vendors' own installers put them. They ask no model and do what they are
 * told: internal/codingagent/driver/fake says how.
 */
export function installCodingAgents(
  user: string,
  names: ("codex" | "claude" | "agy" | "pi")[] = ["codex", "claude", "agy", "pi"],
) {
  const bin = `/home/${user}/.local/bin`
  root(`install -d -o ${user} -g ${user} /home/${user}/.local ${bin}`)
  for (const name of names)
    root(
      `cat > ${bin}/.new && chmod 755 ${bin}/.new && mv ${bin}/.new ${bin}/${name}`,
      readFileSync("../bin/fake-coding"),
    )
}
