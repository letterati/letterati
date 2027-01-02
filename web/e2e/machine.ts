import { execFileSync } from "node:child_process"
import { randomBytes } from "node:crypto"

import { type APIRequestContext, expect, type Page } from "@playwright/test"

import { give } from "./front"

/** The machine `mise run test-ssh` starts. */
const container = "letterati-test-ssh"
const { hostname: host, port } = new URL(process.env.LETTERATI_TEST_SSH_URL!)

interface Space {
  id: string
  place: { name: string }
  state: string
  hostKeyFingerprint?: string
  publicKey: string
}

const root = (script: string, input?: Buffer | string) =>
  execFileSync("docker", ["exec", "-i", container, "sh", "-c", script], {
    encoding: "utf8",
    input,
  })

async function call<T>(request: APIRequestContext, origin: string, method: string, data = {}) {
  const res = await request.post(`/rpc/letterati.v1.${method}`, { data, headers: { origin } })
  expect(res.status(), await res.text()).toBe(200)
  return (await res.json()) as T
}

/** A user of a file's own on that machine, for the tests that need a Space there and are
 * not about connecting one: spaces.spec.ts goes through the steps of the page. */
export function machine(name: string) {
  const user = `w${randomBytes(4).toString("hex")}`
  const run = (command: string, input?: Buffer | string) =>
    execFileSync("docker", ["exec", "-i", container, "su", "-", user, "-c", command], {
      encoding: "utf8",
      input,
    })
  const found = async (request: APIRequestContext, origin: string) => {
    const { spaces = [] } = await call<{ spaces?: Space[] }>(
      request,
      origin,
      "SpaceService/ListSpaces",
    )
    return spaces.find((space) => space.place.name === name)
  }
  return {
    user,
    root,
    run,
    /** Makes the user there. */
    begin() {
      root(`useradd --create-home --shell /bin/bash ${user} && passwd -d ${user}`)
    },
    /** Connects it as a Space, which no agent has. */
    async connect(request: APIRequestContext, origin: string) {
      const place = { name, host, port: Number(port), user }
      const { spaceId } = await call<{ spaceId: string }>(
        request,
        origin,
        "SpaceService/CreateSpace",
        { place },
      )
      let space: Space | undefined
      const state = async () => {
        space = await found(request, origin)
        return space?.state
      }
      await expect.poll(state).toBe("SPACE_STATE_CONFIRM_HOST_KEY")
      const { publicKey, hostKeyFingerprint: fingerprint } = space!
      run("umask 077 && mkdir -p .ssh && cat >> .ssh/authorized_keys", `${publicKey}\n`)
      await call(request, origin, "SpaceService/ConfirmHostKey", { spaceId, fingerprint })
      await expect.poll(state).toBe("SPACE_STATE_CONNECTED")
    },
    /** Has the core find out anew how the coding agents stand there, which it keeps for a
     * while otherwise. */
    async lookAgain(request: APIRequestContext, origin: string) {
      const { id: spaceId } = (await found(request, origin))!
      await call(request, origin, "CodingAgentService/LookAround", { spaceId, again: true })
    },
    /** Gives it to Ferney. */
    async give(page: Page, way: "Exclusive" | "Authorized") {
      await page.goto("/admin/spaces")
      await page.getByRole("main").getByRole("link", { name }).click()
      await give(page, "Ferney", way)
      await expect(page.getByRole("group", { name, exact: true })).toContainText(way)
    },
    /** Takes all of it away: the files that follow begin without a Space. */
    async end(request: APIRequestContext, origin: string) {
      const space = await found(request, origin)
      if (space) await call(request, origin, "SpaceService/DeleteSpace", { spaceId: space.id })
      root(`pkill -KILL -u ${user}; sleep 0.2; userdel --force --remove ${user}`)
    },
  }
}
