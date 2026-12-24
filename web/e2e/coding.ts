import { execFileSync } from "node:child_process"
import { readFileSync } from "node:fs"

/** The machine `mise run test-ssh` starts. */
const machine = "letterati-test-ssh"
const root = (script: string, input?: Buffer) =>
  execFileSync("docker", ["exec", "-i", machine, "sh", "-c", script], { encoding: "utf8", input })

/**
 * Puts coding agents on the test machine for one user there, where the
 * vendors' own installers put them. They ask no model and do what they are
 * told: internal/codingagent/driver/fake says how. It can be done again while
 * they run.
 */
export function installCodingAgents(
  user: string,
  names: ("codex" | "claude" | "agy")[] = ["codex", "claude", "agy"],
) {
  const bin = `/home/${user}/.local/bin`
  root(`install -d -o ${user} -g ${user} /home/${user}/.local ${bin}`)
  for (const name of names)
    root(
      `cat > ${bin}/.new && chmod 755 ${bin}/.new && mv ${bin}/.new ${bin}/${name}`,
      readFileSync("../bin/fake-coding"),
    )
}

/** Takes them away again. */
export function removeCodingAgents(user: string) {
  root(
    `rm -f /home/${user}/.local/bin/codex /home/${user}/.local/bin/claude /home/${user}/.local/bin/agy`,
  )
}

/** What the vendors would say of the account and of the machine; what is left
 * out is as usual. */
export function setCodingAgents(
  user: string,
  settings: Partial<
    Record<
      "codex" | "claude" | "antigravity",
      { signed_out?: boolean; model?: string; effort?: string; not_free?: boolean }
    >
  >,
) {
  const dir = `/home/${user}/.fake-coding`
  root(
    `install -d -o ${user} -g ${user} ${dir} && cat > ${dir}/settings.json`,
    Buffer.from(JSON.stringify(settings)),
  )
}
