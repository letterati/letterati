import { spawn } from "node:child_process"
import { once } from "node:events"

/** Where the core is told to find Lark. */
export const port = 27882

const address = `127.0.0.1:${port}`

/** Lark, with the user's phone (internal/im/lark/larktest). */
export async function lark() {
  const server = spawn("../bin/fake-lark", [address], { stdio: ["ignore", "pipe", "inherit"] })
  // A test that fails never closes it, and the next would wait for the port.
  process.once("exit", () => server.kill())
  await once(server.stdout, "data")
  const ask = async (what: string, form?: Record<string, string>) => {
    const res = await fetch(`http://${address}/control/${what}`, {
      method: form ? "POST" : "GET",
      body: form && new URLSearchParams(form),
    })
    if (!res.ok) throw new Error(`${what}: ${res.status}`)
    return res
  }
  return {
    /** The user scans the code and agrees. The app stands as 2 when all is
     * well, and as 0 while an administrator has to allow it. */
    agree: (status = 2) => ask("agree", { status: `${status}` }),
    /** How the scan stands from now on, such as access_denied. */
    say: (state: string) => ask("say", { state }),
    write: (text: string) => ask("write", { text }),
    /** What the latest bot said. */
    sent: async () => (await (await ask("sent")).json()) as string[],
    close: () => server.kill(),
  }
}
