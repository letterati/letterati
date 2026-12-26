import { WTerm } from "@wterm/dom"
import { GhosttyCore } from "@wterm/ghostty"
import wasm from "@wterm/ghostty/ghostty-vt.wasm?url"

import { m } from "@/paraglide/messages"

const family = '"JetBrains Mono Variable"'
const scrollback = 10_000

export interface Hooks {
  /** What was typed, or what the terminal answers a program. */
  data(text: string): void
  /** The user pasted, with the keyboard or the browser's menu. */
  paste(text: string): void
  resize(): void
  /** Whether the last line is in sight. */
  bottom(at: boolean): void
}

/** Draws a terminal: wterm with the core of Ghostty, the only one with which the keyboard
 * of a phone and the selection of text both work. */
export class Engine {
  private following = true
  private height: number
  private held = false
  private top = 0
  private reading?: Promise<string>

  private host: HTMLElement
  private term: WTerm
  private hooks: Hooks

  private constructor(host: HTMLElement, term: WTerm, hooks: Hooks) {
    this.host = host
    this.term = term
    this.hooks = hooks
    this.height = host.clientHeight
    host.addEventListener("scroll", () => {
      // At another height it was not the reader who scrolled.
      if (host.clientHeight === this.height) this.follow(this.atBottom())
    })
    // A tap focuses the terminal, and on a touch screen that scrolls to the cursor. In
    // the history the reader stays; typing still goes to the bottom.
    host.addEventListener("click", () => {
      if (!this.following) host.scrollTop = this.top
    })
    new ResizeObserver(() => this.fit()).observe(host)
  }

  static async create(host: HTMLElement, px: number, hooks: Hooks) {
    // Cells are measured when the terminal opens: the font has to be there.
    const [core] = await Promise.all([
      GhosttyCore.load({ wasmPath: wasm, scrollbackLines: scrollback }),
      document.fonts.load(`${px}px ${family}`),
      document.fonts.load(`bold ${px}px ${family}`),
    ])
    host.style.setProperty("--term-font-size", `${px}px`)
    host.addEventListener(
      "paste",
      (e) => {
        const text = e.clipboardData?.getData("text")
        if (!text) return // some phones insert it as if it was typed
        e.preventDefault()
        e.stopImmediatePropagation()
        hooks.paste(text)
      },
      true,
    )
    const term = new WTerm(host, {
      core,
      webmcp: false,
      onData: (text) => hooks.data(text),
      onResize: () => hooks.resize(),
    })
    let engine: Engine | undefined
    host.addEventListener(
      "click",
      () => {
        if (engine) engine.top = host.scrollTop
      },
      true,
    )
    await term.init()
    // wterm says it in English alone.
    host.querySelector("textarea")?.setAttribute("aria-description", m.terminal_leave())
    // Left to itself it asks whether it was at the bottom only after a keyboard on the
    // screen has made it shorter, when the answer is always no. So the answer is
    // remembered here, and the terminal is fitted here. Look at this again with every new
    // version of wterm.
    term.autoResize = false
    engine = new Engine(host, term, hooks)
    return engine
  }

  private atBottom() {
    const { scrollHeight, scrollTop, clientHeight } = this.host
    return scrollHeight - scrollTop - clientHeight < 5
  }

  private follow(at: boolean) {
    if (at !== this.following) this.hooks.bottom(at)
    this.following = at
  }

  private selecting() {
    const s = getSelection()
    return !!s && !s.isCollapsed && s.getRangeAt(0).intersectsNode(this.host)
  }

  private fit() {
    if (this.held) return
    if (this.selecting()) this.follow(this.atBottom())
    else if (this.following) this.host.scrollTop = this.host.scrollHeight
    this.height = this.host.clientHeight
    this.term.fit()
  }

  write(data: Uint8Array) {
    this.term.write(data)
  }

  /** Begins again on an empty terminal, without a history. */
  reset() {
    this.term.write("\x1bc\x1b[3J")
  }

  size() {
    return { columns: this.term.cols, rows: this.term.rows }
  }

  /** Keeps the size that old output was drawn for while that is shown again, until
   * `release`. */
  hold(columns: number, rows: number) {
    this.held = true
    this.term.resize(columns, rows)
  }

  release() {
    this.held = false
    this.fit()
  }

  /** What is on the terminal. Two readers would cut each other off, so they share one
   * reading. */
  text() {
    return (this.reading ??= this.read().finally(() => {
      this.reading = undefined
    }))
  }

  private async read(left = 40): Promise<string> {
    try {
      return await this.term.readText()
    } catch (error) {
      // It gives up when output comes in between.
      if ((error as Error).name !== "AbortError" || !left) throw error
      await new Promise((r) => setTimeout(r, 50))
      return this.read(left - 1)
    }
  }

  /** What an arrow key sends, "A" to "D". */
  arrow(direction: string) {
    return (this.term.bridge?.cursorKeysApp() ? "\x1bO" : "\x1b[") + direction
  }

  /** The program takes a pasted line break for Enter. */
  runsLines() {
    return !this.term.bridge?.bracketedPaste()
  }

  pasted(text: string) {
    return this.runsLines()
      ? text.replaceAll("\n", "\r")
      : `\x1b[200~${text.replaceAll("\x1b", "")}\x1b[201~`
  }

  font(px: number) {
    this.host.style.setProperty("--term-font-size", `${px}px`)
    this.fit()
  }

  toBottom() {
    this.host.scrollTop = this.host.scrollHeight
    this.follow(true)
  }

  focus() {
    this.term.focus()
  }
}
