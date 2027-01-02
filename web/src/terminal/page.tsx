import { cn } from "cn"
import { ArrowDown, ArrowLeft, Ellipsis, Square, X } from "lucide-react"
import {
  type ReactNode,
  useCallback,
  useEffect,
  useEffectEvent,
  useRef,
  useState,
  useSyncExternalStore,
} from "react"

import { locale, touch } from "@/lib/look"
import { keep, recall } from "@/lib/preference"
import { isToggle, type Told, zoomOf } from "@/lib/terminal-page"
import { m } from "@/paraglide/messages"
import { Confirm, FontSize } from "@/terminal-parts"
import { Button, buttonVariants } from "@/ui/button"
import { Dialog, DialogClose, DialogContent, DialogTitle } from "@/ui/dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"
import { Textarea } from "@/ui/textarea"

import { CodingVendor } from "@rpc/letterati/v1/coding_agents_pb"

import { type Connection, type Phase, State } from "./connection"
import { asPasted } from "./links"

const fontKey = "letterati.terminal.font"
const [smallest, largest] = [9, 22]
function keptFont() {
  const px = Number(recall(fontKey))
  return px >= smallest && px <= largest ? px : 13
}

const framed = window.parent !== window
/** Only to a page of Letterati's own. */
const tell = (what: Told) => {
  if (framed) window.parent.postMessage(what, location.origin)
}

/** One terminal, as large as the window or the pane that frames it. There it leaves out
 * what the pane has: its name, the way back and its end. */
export function TerminalPage({ connection: c }: { connection: Connection }) {
  const { embed, back, place } = c.target
  const id = "id" in place ? place.id : place.space
  const { task } = c
  const title = task
    ? (task.installs ? m.coding_install_with : m.coding_sign_in_with)({ name: task.name })
    : m.terminal()
  locale.use()
  const { phase, why, space, stopped, again, link, bottom, ctrl } = useSyncExternalStore(
    c.subscribe,
    c.get,
  )
  const [px, setPx] = useState(keptFont)
  const [ending, setEnding] = useState(false)
  /** What waits for a yes before it is pasted. */
  const [pasting, setPasting] = useState<string>()
  const [sheet, setSheet] = useState(false)
  const [put, setPut] = useState("")
  const host = useRef<HTMLDivElement>(null)

  const paste = useCallback(
    (raw: string) => {
      const text = asPasted(raw)
      if (!text || !c.engine) return
      if (text.includes("\n") && c.engine.runsLines()) setPasting(text)
      else c.type(c.engine.pasted(text))
    },
    [c],
  )
  useEffect(() => {
    void c.attach(host.current!, keptFont(), paste).then(() => {
      if (!touch) c.engine?.focus()
    })
  }, [c, paste])
  useEffect(() => {
    document.title = space ? `${space} · ${title}` : title
  }, [space, title])
  // What there was to do here is done.
  useEffect(() => {
    // Where it is framed, what is around it goes on from there.
    if (phase !== "done" || embed) return
    const timer = setTimeout(() => goBack(back), 1_500)
    return () => clearTimeout(timer)
  }, [phase, back, embed])
  useKeyboardRoom()
  useFramed(id, phase)

  const zoom = (by: 1 | -1) => {
    const next = Math.min(largest, Math.max(smallest, px + by))
    setPx(next)
    c.engine?.font(next)
    keep(fontKey, String(next))
  }
  const asked = useEffectEvent(({ source, origin, data }: MessageEvent) => {
    if (!framed || source !== window.parent || origin !== location.origin) return
    const by = zoomOf(data)
    if (by) zoom(by)
  })
  useEffect(() => {
    window.addEventListener("message", asked)
    return () => window.removeEventListener("message", asked)
  }, [])

  async function pasteKey() {
    try {
      paste(await navigator.clipboard.readText())
    } catch {
      // It is not allowed, or there is no such thing without HTTPS: by hand.
      setSheet(true)
    }
  }

  /** Does what a button said, which is gone then; the keyboard goes back to the terminal. */
  const after = (does: Promise<void>) => {
    void does
    if (!touch) c.engine?.focus()
  }

  const usable = phase === "live" || phase === "connecting"
  const standing = (phase === "connecting" || phase === "checking") && (
    <output
      className={cn(
        "caption text-muted-foreground",
        embed && "absolute top-1 right-2 z-20 bg-background px-1",
      )}
    >
      {phase === "checking"
        ? task?.installs
          ? m.coding_install_checking()
          : m.coding_sign_in_checking()
        : again
          ? m.terminal_again()
          : stopped && space
            ? m.terminal_starting({ space })
            : m.terminal_connecting()}
    </output>
  )
  return (
    <div className="flex h-full flex-col bg-background text-foreground">
      {!embed && (
        <header className="flex min-h-12 shrink-0 items-center gap-1 border-b px-2 pt-[env(safe-area-inset-top)] pointer-coarse:min-h-14">
          <Button
            variant="ghost"
            size="icon"
            aria-label={m.nav_back()}
            className="pointer-coarse:size-11"
            onClick={() => goBack(back)}
          >
            <ArrowLeft />
          </Button>
          <h1 className="ui-strong min-w-0 flex-1 truncate">
            {task && space ? `${title} · ${space}` : space || title}
          </h1>
          {standing}
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={m.terminal_more()}
                  className="pointer-coarse:size-11"
                />
              }
            >
              <Ellipsis />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-52">
              <FontSize zoom={zoom} />
              <DropdownMenuSeparator />
              <DropdownMenuItem
                variant="destructive"
                className="pointer-coarse:min-h-11"
                disabled={phase === "none"}
                onClick={() => setEnding(true)}
              >
                <Square />
                {m.terminal_end()}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </header>
      )}
      {task?.vendor === CodingVendor.PI && usable && (
        <p className="ui shrink-0 border-b px-4 py-2 text-pretty">{m.coding_pi_login()}</p>
      )}
      <main className="relative min-h-0 flex-1 pt-1.5 pl-2.5">
        <div ref={host} className="size-full" aria-label={m.terminal()} />
        {embed && standing}
        {!bottom && (
          <Button
            variant="outline"
            size="sm"
            className="absolute right-4 bottom-3 pointer-coarse:h-11"
            onClick={() => c.engine?.toBottom()}
          >
            <ArrowDown />
            {m.chat_newest()}
          </Button>
        )}
        <Instead
          phase={phase}
          why={why}
          shown={again}
          embed={embed}
          starts={stopped ? space : ""}
          task={task}
          open={() => after(c.open())}
          restart={() => after(c.restart())}
          take={() => after(c.follow(true))}
          back={back}
        />
      </main>
      {(touch || task) && usable && link && link !== put && (
        <div className="flex shrink-0 gap-1.5 border-t px-2 py-1.5">
          <a
            href={link}
            target="_blank"
            rel="noopener noreferrer"
            className={cn(
              buttonVariants({ variant: "outline" }),
              "min-w-0 pointer-coarse:h-11 pointer-coarse:flex-1",
            )}
          >
            <span className="truncate">{m.terminal_link({ host: new URL(link).host })}</span>
          </a>
          <Button
            variant="ghost"
            aria-label={m.terminal_link_close()}
            className="pointer-coarse:size-11"
            onClick={() => setPut(link)}
          >
            <X />
          </Button>
        </div>
      )}
      {phase === "over" && again && (
        <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-2 border-t px-4 py-2 pb-[max(--spacing(2),env(safe-area-inset-bottom))]">
          <output className="ui min-w-0 flex-1 text-pretty">{words(why, task)}</output>
          <Button
            variant="outline"
            className="pointer-coarse:h-11"
            onClick={() => after(c.restart())}
          >
            {task ? m.first_again() : m.terminal_restart()}
          </Button>
        </div>
      )}
      {touch && usable && <Keys connection={c} ctrl={ctrl} paste={() => void pasteKey()} />}

      <Confirm
        open={ending}
        title={m.terminal_end_ask()}
        text={m.terminal_end_text()}
        yes={m.terminal_end()}
        failed={m.terminal_end_failed()}
        act={() => c.end()}
        done={() => goBack(back)}
        close={() => setEnding(false)}
      />
      <Confirm
        open={pasting !== undefined}
        title={m.terminal_paste_ask()}
        quote={pasting}
        yes={m.terminal_paste()}
        act={async () => c.type(c.engine!.pasted(pasting!))}
        close={() => {
          setPasting(undefined)
          c.engine?.focus()
        }}
      />
      <Sheet open={sheet} close={() => setSheet(false)} paste={paste} />
    </div>
  )
}

type Task = Connection["task"]

const words = (why: State, task: Task) =>
  why === State.RESTARTED
    ? m.terminal_restarted()
    : why === State.LOST
      ? m.terminal_lost()
      : why === State.STOPPED
        ? m.terminal_stopped()
        : task
          ? (task.installs ? m.coding_install_not : m.coding_sign_in_not)({ name: task.name })
          : m.terminal_exited()

/** Stands where the terminal would, when there is none to show. */
function Instead({
  phase,
  why,
  shown,
  embed,
  starts,
  task,
  open,
  restart,
  take,
  back,
}: {
  phase: Phase
  why: State
  /** Its last screen is there, and stays. */
  shown: boolean
  embed: boolean
  /** The Space whose machine starts with a terminal. */
  starts: string
  /** What is to be done here with a coding agent. */
  task: Task
  open(): void
  restart(): void
  take(): void
  back: string
}) {
  const tall = "pointer-coarse:h-11"
  const [text, act] = ((): [string, ReactNode] | [] => {
    switch (phase) {
      case "done":
        return [
          (task?.installs ? m.coding_installed : m.coding_signed_in)({ name: task?.name ?? "" }),
          !embed && (
            <Button key="back" className={tall} onClick={() => goBack(back)}>
              {m.nav_back()}
            </Button>
          ),
        ]
      case "over":
        if (shown) return []
        return [
          words(why, task),
          <Button key="restart" className={tall} onClick={restart}>
            {task ? m.first_again() : m.terminal_restart()}
          </Button>,
        ]
      case "none":
        return [
          starts ? m.terminal_starts({ space: starts }) : m.terminal_none(),
          <Button key="open" className={tall} onClick={open}>
            {m.terminal_new()}
          </Button>,
        ]
      case "in-use":
        return [
          m.terminal_in_use(),
          <Button key="take" className={tall} onClick={take}>
            {m.terminal_take()}
          </Button>,
        ]
      case "logged-out":
        return [
          m.terminal_logged_out(),
          // The page around it says so too, and has the way in.
          !embed && (
            <a key="login" href={back} className={cn(buttonVariants(), tall)}>
              {m.login_title()}
            </a>
          ),
        ]
      case "failed":
        return [
          m.terminal_failed(),
          <Button key="again" className={tall} onClick={() => location.reload()}>
            {m.first_again()}
          </Button>,
        ]
      default:
        return []
    }
  })()
  if (!text) return null
  return (
    <div className="absolute inset-0 z-10 flex flex-col items-start gap-3 bg-background px-4 py-3">
      <output className="ui text-pretty">{text}</output>
      {act}
    </div>
  )
}

/** What the keyboard of a phone does not have. */
function Keys({
  connection: c,
  ctrl,
  paste,
}: {
  connection: Connection
  ctrl: boolean
  paste(): void
}) {
  const [more, setMore] = useState(false)
  const arrow = (to: string) => () => c.type(c.engine!.arrow(to))
  const send = (text: string) => () => c.type(text)
  const row = "flex gap-1"
  return (
    <div
      role="toolbar"
      aria-label={m.terminal_keys()}
      className="grid shrink-0 gap-1 border-t px-1.5 pt-1.5 pb-[max(--spacing(1.5),env(safe-area-inset-bottom))]"
    >
      {more && (
        <div className={row}>
          <Key name={m.terminal_key_left()} press={arrow("D")}>
            ←
          </Key>
          <Key name={m.terminal_key_right()} press={arrow("C")}>
            →
          </Key>
          <Key press={send("\x1b[Z")}>⇧Tab</Key>
          <Key press={send("\x1b[5~")}>PgUp</Key>
          <Key press={send("\x1b[6~")}>PgDn</Key>
          <Key name={m.terminal_key_enter()} press={send("\r")}>
            ⏎
          </Key>
        </div>
      )}
      <div className={row}>
        <Key press={send("\x1b")}>Esc</Key>
        <Key press={send("\t")}>Tab</Key>
        <Key pressed={ctrl} press={() => c.toggleCtrl()}>
          Ctrl
        </Key>
        <Key name={m.terminal_key_up()} press={arrow("A")}>
          ↑
        </Key>
        <Key name={m.terminal_key_down()} press={arrow("B")}>
          ↓
        </Key>
        <Key press={paste}>{m.terminal_paste()}</Key>
        <Key name={m.terminal_key_more()} pressed={more} press={() => setMore(!more)}>
          ⋯
        </Key>
      </div>
    </div>
  )
}

const Key = ({
  name,
  pressed,
  press,
  children,
}: {
  name?: string
  pressed?: boolean
  press(): void
  children: ReactNode
}) => (
  <Button
    variant="outline"
    aria-label={name}
    aria-pressed={pressed}
    className="h-11 min-w-0 flex-1 touch-manipulation px-1 font-normal aria-pressed:border-primary aria-pressed:bg-primary aria-pressed:text-primary-foreground"
    // The keyboard stays where it is.
    onPointerDown={(e) => e.preventDefault()}
    onMouseDown={(e) => e.preventDefault()}
    onClick={press}
  >
    {children}
  </Button>
)

/** Where one pastes by hand, when the browser does not let the page read the clipboard. */
function Sheet({
  open,
  close,
  paste,
}: {
  open: boolean
  close(): void
  paste(text: string): void
}) {
  const [text, setText] = useState("")
  function leave() {
    setText("")
    close()
  }
  return (
    <Dialog open={open} onOpenChange={(to) => !to && leave()}>
      <DialogContent showCloseButton={false}>
        <DialogTitle className="ui-strong">{m.terminal_paste()}</DialogTitle>
        <Textarea
          value={text}
          rows={3}
          aria-label={m.terminal_paste_text()}
          autoComplete="off"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          className="code max-h-40 break-all"
          onChange={(e) => setText(e.target.value)}
        />
        <div className="flex justify-end gap-2">
          <DialogClose render={<Button variant="ghost" className="pointer-coarse:h-11" />}>
            {m.space_leave()}
          </DialogClose>
          <Button
            className="pointer-coarse:h-11"
            disabled={!text}
            onClick={() => {
              leave()
              paste(text)
            }}
          >
            {m.terminal_paste()}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  )
}

/** Keeps the page as high as what the keyboard leaves of it. Where the browser does that
 * by itself, nothing changes. */
function useKeyboardRoom() {
  useEffect(() => {
    const view = window.visualViewport
    if (!view) return
    function fit() {
      document.body.style.height = `${view!.height}px`
      document.body.style.transform = view!.offsetTop ? `translateY(${view!.offsetTop}px)` : ""
    }
    view.addEventListener("resize", fit)
    view.addEventListener("scroll", fit)
    fit()
    return () => {
      view.removeEventListener("resize", fit)
      view.removeEventListener("scroll", fit)
    }
  }, [])
}

/** Goes back to where the user came from, as they left it: a tab of its own closes, and a
 * page in the same one goes back in the history. */
function goBack(to: string) {
  if (history.length > 1) history.back()
  else window.close()
  // Neither worked: there is nothing to close or to go back to.
  const timer = setTimeout(() => location.replace(to), 500)
  window.addEventListener("pagehide", () => clearTimeout(timer), { once: true })
}

/** Tells the pane around it how the terminal stands, that the user is at work here, and
 * of the keys that open and shut the pane: they would never reach it. */
function useFramed(terminal: string, phase: Phase) {
  useEffect(() => {
    if (phase === "live" || phase === "over") tell({ terminal, over: phase === "over" })
    if (phase === "done") tell({ terminal, done: true })
  }, [terminal, phase])
  useEffect(() => {
    let last = 0
    function used(e: Event) {
      if (!e.isTrusted || Date.now() - last < 1_000) return
      last = Date.now()
      tell({ terminal, used: true })
    }
    function keys(e: KeyboardEvent) {
      if (!framed || !isToggle(e)) return
      e.preventDefault()
      e.stopImmediatePropagation()
      tell({ terminal, toggle: true })
    }
    window.addEventListener("keydown", keys, true)
    for (const kind of ["keydown", "pointerdown", "wheel"])
      window.addEventListener(kind, used, { capture: true, passive: true })
    return () => {
      window.removeEventListener("keydown", keys, true)
      for (const kind of ["keydown", "pointerdown", "wheel"])
        window.removeEventListener(kind, used, { capture: true })
    }
  }, [terminal])
}
