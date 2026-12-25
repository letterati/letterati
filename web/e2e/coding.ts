import { execFileSync } from "node:child_process"
import { readFileSync } from "node:fs"

/** The machine `mise run test-ssh` starts, or one of another name that was started
 * the same way, for whom that one is in use. */
export const machine = process.env.LETTERATI_TEST_SSH_MACHINE ?? "letterati-test-ssh"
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

/** Takes them away again. */
export function removeCodingAgents(user: string) {
  root(`cd /home/${user}/.local/bin && rm -f codex claude agy pi`)
}

/** What the vendors would say of the account and of the machine; what is left
 * out is as usual. */
export function setCodingAgents(
  user: string,
  settings: Partial<
    Record<
      "codex" | "claude" | "antigravity" | "pi",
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
