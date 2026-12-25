import { spawn } from "node:child_process"
import { once } from "node:events"

/** Where the core is told to find Kibotos Cloud. */
export const port = 27883

const address = `127.0.0.1:${port}`

/** A Kibotos Cloud whose machines are containers (internal/space/kibotostest), made by
 * the same keeper as the core's. */
export async function kibotos() {
  const server = spawn("../bin/fake-kibotos", [address, "test-results/keeper.sock"], {
    stdio: ["ignore", "pipe", "inherit"],
  })
  // A test that fails never closes it, and the next would wait for the port.
  process.once("exit", () => server.kill())
  await once(server.stdout, "data")
  const tell = async (what: string, form: Record<string, string> = {}) => {
    const res = await fetch(`http://${address}/control/${what}`, {
      method: "POST",
      body: new URLSearchParams(form),
    })
    if (!res.ok) throw new Error(`${what}: ${res.status}`)
    return res.text()
  }
  return {
    /** An API key, with all that is needed unless scopes are named. */
    key: (scopes = "") => tell("key", { scopes }),
    kill: (key: string) => tell("kill", { key }),
    /** Keeps machines in a status, such as creating, until go. */
    hold: (status: string) => tell("hold", { status }),
    go: () => tell("go"),
    /** Somebody deletes a machine there. */
    lose: (id: string) => tell("lose", { id }),
    close: () => server.kill(),
  }
}
