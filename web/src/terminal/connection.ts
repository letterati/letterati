import { Code, ConnectError, createClient } from "@connectrpc/connect"

import { transport } from "@/lib/core"
import type { Target } from "@/lib/terminal-page"
import { vendors } from "@/lib/vendors"
import { CodingAgentService } from "@rpc/letterati/v1/coding_agents_pb"
import { TerminalService, TerminalState as State } from "@rpc/letterati/v1/terminals_pb"

import { Engine, type Hooks } from "./engine"
import { control, lastLink } from "./links"

const api = createClient(TerminalService, transport)
const coding = createClient(CodingAgentService, transport)

export { State }

/** How the page stands with the terminal: while it is connecting, nothing typed goes
 * through and what was shown stays. The others have no terminal to show, but `over`: when
 * it ended here by itself, its last screen stays. Of a Space there may be `none` yet. */
export type Phase =
  | "connecting"
  | "live"
  | "over"
  | "none"
  | "in-use"
  | "logged-out"
  | "failed"
  /** There was a task: whether that is done is looked at, and it is. */
  | "checking"
  | "done"

export interface Snapshot {
  phase: Phase
  /** Why it is over. */
  why: State
  /** What the Space is called whose own terminal it is. */
  space: string
  /** The machine there is stopped, until a terminal is opened. */
  stopped: boolean
  /** The page has shown the terminal before: it connects again. */
  again: boolean
  link: string
  /** The last line is in sight. */
  bottom: boolean
  /** Ctrl in the row of keys goes with the next key, from whatever keyboard. */
  ctrl: boolean
}

// What holds the terminal says something every second, and forgets a page that has said
// nothing for ten (internal/space/daemon/terminal.go).
const patience = 2_500
/** A connection over a slow network may take longer to begin. */
const firstPatience = 8_000
const aliveEvery = 3_000
const retryAfter = 500
const retryAtMost = 4_000
const mostAtOnce = 8192

const name = () => crypto.getRandomValues(new Uint32Array(4)).join("-")
const visible = () => document.visibilityState === "visible"
const wait = (ms: number) => new Promise((r) => setTimeout(r, ms))
const encoder = new TextEncoder()

/** Uses one terminal from this page. */
export class Connection {
  engine?: Engine
  private snapshot: Snapshot = {
    phase: "connecting",
    why: State.UNSPECIFIED,
    space: "",
    stopped: false,
    again: false,
    link: "",
    bottom: true,
    ctrl: false,
  }
  private listeners = new Set<() => void>()
  private attached = false

  private page = ""
  private stream = ""
  private own?: AbortController
  private offset = 0n
  private lastHeard = 0
  private heard = false
  private replaying = true
  private redraw = true
  private told = ""
  private looking?: number
  private pause = retryAfter

  private queue = ""
  private number = 0n
  private sending = false

  readonly target: Target
  /** The terminal; empty until that of a Space was looked up. */
  private id: string
  /** What this tab knows the terminal by. */
  private key: string
  /** The user came here just now; a page that is loaded anew is the same visit. */
  private entered: boolean

  constructor(target: Target, entered: boolean) {
    const { place } = target
    this.target = target
    this.id = "id" in place ? place.id : ""
    this.key =
      "id" in place
        ? place.id
        : [place.space, place.task?.what, place.task?.vendor].filter(Boolean).join(".")
    this.entered = entered
  }

  private get one() {
    return { place: this.place, id: this.id }
  }

  private get place() {
    const { place } = this.target
    return "room" in place
      ? { roomId: place.room }
      : {
          spaceId: place.space,
          [this.task?.installs ? "installs" : "signsIn"]: this.task?.vendor,
        }
  }

  /** The coding agent that the user installs here, or signs in with. */
  get task() {
    const { place } = this.target
    if (!("space" in place) || !place.task) return undefined
    const { what, vendor } = place.task
    return { ...vendors[vendor]!, installs: what === "install" }
  }

  /** Finds out whether the task is done now that what ran has ended, which only the program
   * itself can say. If not, the user can try again. */
  private async check(why = State.EXITED) {
    const { place } = this.target
    this.stop({ phase: "checking" })
    try {
      const { programs } = await coding.listCodingPrograms({
        spaceId: "space" in place ? place.space : "",
      })
      const one = programs.find((p) => p.standing?.vendor === this.task?.vendor)?.standing
      if (this.task?.installs ? one?.installed : one?.signedIn) return this.set({ phase: "done" })
    } catch {
      // Then nobody knows, and what the program said last is still there to read.
    }
    this.set({ phase: "over", why })
  }

  subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => void this.listeners.delete(listener)
  }

  get = () => this.snapshot

  private set(patch: Partial<Snapshot>) {
    this.snapshot = { ...this.snapshot, ...patch }
    for (const listener of this.listeners) listener()
  }

  /** Draws the terminal in host, and begins. Only the first call counts. */
  async attach(host: HTMLElement, px: number, paste: Hooks["paste"]) {
    if (this.attached) return
    this.attached = true
    try {
      ;[this.engine, this.page] = await Promise.all([
        Engine.create(host, px, {
          data: (text) => this.type(text),
          paste,
          resize: () => void this.resize(),
          bottom: (bottom) => this.set({ bottom }),
        }),
        pageOf(this.key),
      ])
    } catch {
      this.set({ phase: "failed" })
      return
    }
    document.addEventListener("visibilitychange", () => {
      if (visible()) this.back()
      else this.away()
    })
    window.addEventListener("pagehide", () => this.away())
    window.addEventListener("pageshow", () => this.back())
    window.addEventListener("online", () => this.back())
    setInterval(() => {
      if (visible() && this.silent()) this.back()
    }, 1_000)
    setInterval(() => {
      if (visible()) this.present(true)
    }, aliveEvery)
    if (this.id) await this.follow(this.target.take && this.entered)
    else await this.enter()
  }

  /** Looks for the terminal of a Space, and opens one when the user came here just now and
   * there is none, or only one whose shell has exited: a machine that is stopped starts for
   * that. One that is over for another reason says so. */
  private async enter(): Promise<void> {
    this.stream = ""
    this.set({ phase: "connecting" })
    try {
      const { terminals, space, stopped } = await api.listTerminals({ place: this.place })
      this.set({ space, stopped })
      const [one] = terminals
      this.id = one?.id ?? ""
      if (one?.state === State.EXITED && this.entered) {
        if (!this.target.directory) return await this.restart()
        // That would begin where it began before.
        await this.end()
        return await this.open()
      }
      if (one) return await this.follow(this.target.take && this.entered)
      if (this.entered) return await this.open()
      return this.stop({ phase: "none" })
    } catch (error) {
      if (!this.worth(error)) return
    }
    await this.rest()
    return this.enter()
  }

  /** Opens the terminal of a Space. */
  async open(): Promise<void> {
    this.blank()
    try {
      const { terminal } = await api.openTerminal({
        place: this.place,
        directory: encoder.encode(this.target.directory ?? ""),
        ...this.engine!.size(),
      })
      this.id = terminal!.id
    } catch (error) {
      if (!this.worth(error)) return
      await this.rest()
      return this.open()
    }
    this.set({ stopped: false })
    return this.follow()
  }

  private blank() {
    this.set({ phase: "connecting", again: false, link: "" })
    this.engine!.reset()
    this.offset = 0n
    this.redraw = true
  }

  /** Whether another page has ended the terminal of a Space, which may get a new one. */
  private gone(error: unknown) {
    return "space" in this.target.place && ConnectError.from(error).code === Code.NotFound
  }

  /** Whether what failed is worth another try; if not, it is shown. */
  private worth(error: unknown) {
    switch (ConnectError.from(error).code) {
      case Code.Unauthenticated:
        this.stop({ phase: "logged-out" })
        return false
      case Code.InvalidArgument:
      case Code.NotFound:
      case Code.FailedPrecondition:
      case Code.PermissionDenied:
        this.stop({ phase: "failed" })
        return false
    }
    return true
  }

  private stop(patch: Partial<Snapshot>) {
    this.own?.abort()
    this.stream = ""
    this.queue = ""
    this.set(patch)
  }

  private async rest() {
    await wait(this.pause)
    this.pause = Math.min(this.pause * 2, retryAtMost)
  }

  /** Begins the terminal again once it is over, on an empty screen. */
  async restart(): Promise<void> {
    this.blank()
    try {
      await api.restartTerminal({ ...this.one, ...this.engine!.size() })
    } catch (error) {
      if (this.gone(error)) return this.open()
      if (!this.worth(error)) return
      await this.rest()
      return this.restart()
    }
    this.set({ stopped: false })
    return this.follow()
  }

  /** Uses the terminal until something ends that, and connects again after a break. */
  async follow(take = false): Promise<void> {
    this.own?.abort()
    const own = (this.own = new AbortController())
    const engine = this.engine!
    this.stream = name()
    // What was not sent stays unsent: nobody sees what it would do.
    this.queue = ""
    this.number = 0n
    this.told = ""
    this.replaying = true
    this.heard = false
    this.lastHeard = Date.now()
    this.set({ phase: "connecting" })
    let over: State | undefined
    try {
      const events = api.followTerminal(
        {
          ...this.one,
          page: this.page,
          stream: this.stream,
          count: nextCount(this.key),
          offset: this.offset,
          take,
          entered: this.entered,
        },
        { signal: own.signal },
      )
      for await (const { event } of events) {
        if (own.signal.aborted) return
        this.heard = true
        this.lastHeard = Date.now()
        switch (event.case) {
          case "output": {
            const { reset, columns, rows, data, end } = event.value
            if (reset) {
              engine.reset()
              this.replaying = true
            }
            if (columns && rows) engine.hold(columns, rows)
            if (data.length) engine.write(data)
            this.offset = end
            this.look()
            break
          }
          case "caughtUp":
            engine.release()
            this.replaying = false
            this.pause = retryAfter
            this.entered = false
            this.set({ phase: "live", again: true })
            void this.resize(true)
            break
          case "inUse":
            return this.stop({ phase: "in-use" })
          case "over":
            over = event.value
            break
        }
      }
      if (over !== undefined && !own.signal.aborted) {
        engine.release()
        if (this.task && over === State.EXITED) return await this.check()
        return this.stop({ phase: "over", why: over })
      }
    } catch (error) {
      if (own.signal.aborted) return
      if (this.gone(error)) {
        this.entered = false
        return this.task ? this.check(State.LOST) : this.enter()
      }
      if (!this.worth(error)) return
    }
    if (own.signal.aborted) return
    this.set({ phase: "connecting" })
    await this.rest()
    if (!own.signal.aborted) return this.follow()
  }

  /** A connection stands or is being made. */
  private using() {
    const { phase } = this.snapshot
    return this.stream !== "" && (phase === "connecting" || phase === "live")
  }

  private silent() {
    return this.using() && Date.now() - this.lastHeard > (this.heard ? patience : firstPatience)
  }

  /** The user looks at the page again. A connection may be dead after a while away
   * without saying so. */
  private back() {
    if (!this.using() || !visible()) return
    if (this.silent()) void this.follow()
    else this.present(true)
  }

  /** A page that nobody looks at does not use the terminal: another one need not take it
   * over. */
  private away() {
    this.queue = ""
    this.present(false)
  }

  private present(present: boolean) {
    if (!this.using()) return
    api
      .setTerminalPresence({ ...this.one, page: this.page, stream: this.stream, present })
      .catch(() => {}) // the stream says what is wrong
  }

  /** Sends what was typed. What comes while old output is shown again is no answer to
   * anything that is asked now. */
  type(text: string) {
    if (!this.stream || this.replaying) return
    let typed = text
    if (this.snapshot.ctrl && text.length === 1) {
      this.set({ ctrl: false })
      typed = control(text)
    }
    this.queue += typed
    void this.send()
  }

  toggleCtrl() {
    this.set({ ctrl: !this.snapshot.ctrl })
  }

  private async send() {
    if (this.sending) return
    this.sending = true
    while (this.queue) {
      const { stream } = this
      // Never half of a character that takes two.
      let n = Math.min(this.queue.length, mostAtOnce)
      const last = this.queue.charCodeAt(n - 1)
      if (n < this.queue.length && last >= 0xd800 && last < 0xdc00) n--
      const data = encoder.encode(this.queue.slice(0, n))
      this.queue = this.queue.slice(n)
      // oxlint-disable-next-line no-await-in-loop -- one after another is the point
      await this.deliver(stream, ++this.number, data)
    }
    this.sending = false
  }

  /** Sends one piece until it is there. With the same number that is safe: it is applied
   * once. */
  private async deliver(
    stream: string,
    number: bigint,
    data: Uint8Array<ArrayBuffer>,
  ): Promise<void> {
    if (stream !== this.stream) return
    try {
      await api.writeTerminal({ ...this.one, page: this.page, stream, number, data })
    } catch (error) {
      const { code } = ConnectError.from(error)
      if (code === Code.Aborted || code === Code.Unauthenticated || code === Code.NotFound) {
        if (stream === this.stream) this.queue = ""
        return
      }
      await wait(300)
      return this.deliver(stream, number, data)
    }
  }

  private async resize(caughtUp = false) {
    if (!this.engine || !this.stream || this.replaying) return
    const { columns, rows } = this.engine.size()
    const size = `${columns}x${rows}`
    // What a program drew may be gone from what is kept: the first time it draws again.
    const redraw = caughtUp && this.redraw
    if (this.told === size && !redraw) return
    this.told = size
    this.redraw &&= !redraw
    try {
      await api.resizeTerminal({
        ...this.one,
        page: this.page,
        stream: this.stream,
        columns,
        rows,
        redraw,
      })
    } catch {
      this.told = "" // the next connection says it again
    }
  }

  private look() {
    clearTimeout(this.looking)
    this.looking = window.setTimeout(async () => {
      const link = lastLink(await this.engine!.text(), this.engine!.size().columns) ?? ""
      if (link !== this.snapshot.link) this.set({ link })
    }, 150)
  }

  /** Ends the terminal with all that runs in it. */
  async end() {
    await api.endTerminal(this.one)
  }
}

/** Names this tab for a terminal, the same after it is loaded anew. A tab that was copied
 * has the name too: whoever holds the lock keeps it, and the copy takes another. */
async function pageOf(terminal: string) {
  const key = `letterati.terminal.page.${terminal}`
  let page = name()
  try {
    page = sessionStorage.getItem(key) ?? page
  } catch {
    // Storage is off: every load is a page of its own.
  }
  // Browsers have locks only over HTTPS and on the machine itself.
  if (navigator.locks) {
    // The page that is loaded anew may let go a moment later.
    let got = await hold(page)
    for (let i = 0; !got && i < 10; i++) {
      // oxlint-disable-next-line no-await-in-loop
      await wait(50)
      // oxlint-disable-next-line no-await-in-loop
      got = await hold(page)
    }
    if (!got) {
      page = name()
      await hold(page)
    }
  }
  try {
    sessionStorage.setItem(key, page)
  } catch {
    // As above.
  }
  return page
}

const hold = (page: string) =>
  new Promise<boolean>((got) => {
    void navigator.locks.request(
      `letterati.terminal.${page}`,
      { ifAvailable: true },
      async (lock) => {
        got(lock !== null)
        // For as long as the page is there.
        if (lock) await new Promise(() => {})
      },
    )
  })

let counted = 0

/** Grows with every connection of this page, also when it is loaded anew. */
function nextCount(terminal: string) {
  const key = `letterati.terminal.count.${terminal}`
  try {
    counted = Math.max(counted, Number(sessionStorage.getItem(key)))
    sessionStorage.setItem(key, String(counted + 1))
  } catch {
    // As in pageOf.
  }
  return BigInt(++counted)
}
