import { Tabs } from "@base-ui/react/tabs"
import { useMutation } from "@tanstack/react-query"
import { cn } from "cn"
import { Ellipsis, ExternalLink, GitBranch, Plus, X } from "lucide-react"
import { useEffect, useEffectEvent, useRef, useState } from "react"

import { Failed, Say, useOn } from "@/aside-work"
import { legible } from "@/lib/bytes"
import { last } from "@/lib/path"
import { plain } from "@/lib/plain"
import { usedWithin } from "@/lib/presence"
import { hrefOf, told } from "@/lib/terminal-page"
import {
  end,
  isAlive,
  movedTo,
  namesOf,
  open,
  refresh,
  show,
  type Terminal,
  useShown,
  useTerminals,
} from "@/lib/terminals"
import { Sight } from "@/lib/workplace"
import { m } from "@/paraglide/messages"
import { Path } from "@/quoted"
import { Confirm, FontSize } from "@/terminal-parts"
import { Button, buttonVariants } from "@/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"

const small = "max-md:size-11 pointer-coarse:size-11"

/** The user's terminals where the coding agent of a room works. Only the one that is
 * shown is in the page, and connected: each is a page of its own (terminal.html). It goes
 * on without anybody who looks. */
export function Terminals({ shown, toggle }: { shown: boolean; toggle(): void }) {
  const { room, name, space, place, sight } = useOn()
  const { id: chosen, dismissed } = useShown(room)
  const list = useTerminals(room, shown && sight !== undefined && sight !== Sight.SHUT)
  const [ending, setEnding] = useState<Terminal>()
  const frame = useRef<HTMLIFrameElement>(null)
  const start = useMutation({
    mutationFn: async (directory?: string) => show(room, { id: await open(room, directory) }),
  })
  /** Puts one away in which nothing runs any more. */
  const close = useMutation({ mutationFn: (id: string) => end(room, id) })
  /** The one that is shown is over, or runs again, as its page says. */
  const [over, setOver] = useState<Readonly<Record<string, boolean>>>({})

  const heard = useEffectEvent(({ source, origin, data }: MessageEvent) => {
    if (origin !== location.origin || !source || source !== frame.current?.contentWindow) return
    const said = told(data)
    if (!said) return
    if (said.used) usedWithin()
    if (said.toggle) toggle()
    if (said.over === undefined || (over[said.terminal] ?? false) === said.over) return
    setOver({ ...over, [said.terminal]: said.over })
    void refresh()
  })
  useEffect(() => {
    window.addEventListener("message", heard)
    return () => window.removeEventListener("message", heard)
  }, [])

  if (sight === Sight.SHUT) return <Say>{m.terminal_shut({ name })}</Say>
  if (!list.data) {
    if (list.error) return <Failed error={list.error} again={() => void list.refetch()} />
    return <output className="ui px-4 py-3 text-muted-foreground">{m.work_loading()}</output>
  }

  const terminals = list.data
  const now = terminals.find((t) => t.id === chosen) ?? terminals.at(-1)
  const names = namesOf(terminals, m.terminal())
  const nameOf = (id: string) => plain(legible(names.get(id) ?? ""))
  const done = (t: Terminal) => over[t.id] ?? !isAlive(t)
  const moved = movedTo(place?.recent, now, terminals)
  const trees = place && place.trees.length > 1 ? place.trees : []
  const failure = (start.error || close.error) && (
    <p role="alert" className="ui px-4 py-2 text-pretty text-stuck">
      {start.error ? m.terminal_open_failed() : m.terminal_end_failed()}
    </p>
  )
  // It may take a while until a machine that was stopped has started.
  const starting = start.isPending && sight === Sight.STOPPED && m.terminal_starting({ space })

  if (!now)
    return (
      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
        {sight === Sight.STOPPED && !start.isPending && (
          <Say className="pb-0">{m.terminal_starts({ space })}</Say>
        )}
        {starting && <output className="ui px-4 pt-3 text-muted-foreground">{starting}</output>}
        {trees.length > 0 ? (
          <>
            <h3 className="label px-4 pt-3 pb-1.5 text-muted-foreground">{m.terminal_new()}</h3>
            <ul>
              {trees.map((tree) => (
                <li key={tree.path}>
                  <button
                    type="button"
                    disabled={start.isPending}
                    className="flex min-h-11 w-full items-center gap-2.5 px-4 py-1.5 text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset disabled:opacity-50"
                    onClick={() => start.mutate(tree.path)}
                  >
                    <Tree tree={tree} recent={tree.path === place?.recent} />
                  </button>
                </li>
              ))}
            </ul>
          </>
        ) : (
          <div className="px-4 py-3">
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              disabled={start.isPending}
              onClick={() => start.mutate(undefined)}
            >
              <Plus />
              {m.terminal_new()}
            </Button>
          </div>
        )}
        {failure}
      </div>
    )

  const plus = (
    <Button
      variant="ghost"
      size="icon-sm"
      aria-label={m.terminal_new()}
      disabled={start.isPending}
      className={cn("text-muted-foreground", small)}
      onClick={trees.length > 0 ? undefined : () => start.mutate(undefined)}
    >
      <Plus />
    </Button>
  )
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex shrink-0 items-center gap-0.5 border-b py-1.5 pr-2 pl-2.5 max-md:py-0">
        <Tabs.Root
          value={now.id}
          onValueChange={(id: string) => show(room, { id })}
          className="min-w-0"
        >
          <Tabs.List
            aria-label={m.terminal()}
            className="flex gap-0.5 overflow-x-auto [scrollbar-width:none]"
          >
            {terminals.map((t) => (
              <div
                key={t.id}
                ref={t.id === now.id ? inSight : undefined}
                className={cn(
                  "flex shrink-0 items-center",
                  t.id === now.id ? "bg-accent" : "text-muted-foreground hover:bg-accent/60",
                )}
              >
                <Tabs.Tab
                  value={t.id}
                  title={plain(legible(t.directory)) || undefined}
                  className="label flex h-7 max-w-44 items-center gap-1.5 pl-2.5 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset max-md:h-11 pointer-coarse:h-11"
                >
                  {done(t) && (
                    <span className="size-1.5 shrink-0 rounded-full bg-muted-foreground">
                      <span className="sr-only">{m.terminal_over()}</span>
                    </span>
                  )}
                  <span className="truncate">{nameOf(t.id)}</span>
                </Tabs.Tab>
                <button
                  type="button"
                  aria-label={
                    done(t)
                      ? m.terminal_close_named({ name: nameOf(t.id) })
                      : m.terminal_end_named({ name: nameOf(t.id) })
                  }
                  className="grid size-7 place-items-center text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset max-md:size-11 pointer-coarse:size-11"
                  onClick={() => (done(t) ? close.mutate(t.id) : setEnding(t))}
                >
                  <X className="size-3.5" />
                </button>
              </div>
            ))}
          </Tabs.List>
        </Tabs.Root>
        {trees.length > 0 ? (
          <DropdownMenu>
            <DropdownMenuTrigger render={plus} />
            <DropdownMenuContent className="w-80 max-w-(--available-width)">
              {trees.map((tree) => (
                <DropdownMenuItem
                  key={tree.path}
                  className="pointer-coarse:min-h-11"
                  onClick={() => start.mutate(tree.path)}
                >
                  <Tree tree={tree} recent={tree.path === place?.recent} />
                </DropdownMenuItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        ) : (
          plus
        )}
        <span className="flex-1" />
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={m.terminal_more()}
                className={cn("text-muted-foreground", small)}
              />
            }
          >
            <Ellipsis />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-52">
            <FontSize
              zoom={(by) =>
                frame.current?.contentWindow?.postMessage({ zoom: by }, location.origin)
              }
            />
          </DropdownMenuContent>
        </DropdownMenu>
        <a
          href={hrefOf(room, now.id, location.pathname + location.search)}
          target="_blank"
          rel="noopener"
          aria-label={m.terminal_in_tab()}
          title={m.terminal_in_tab()}
          className={cn(
            buttonVariants({ variant: "ghost", size: "icon-sm" }),
            "text-muted-foreground",
            small,
          )}
        >
          <ExternalLink />
        </a>
      </div>
      {starting && <output className="ui px-4 py-2 text-muted-foreground">{starting}</output>}
      {failure}
      {moved && moved !== dismissed && (
        <div className="flex shrink-0 items-center gap-2 border-b py-1 pr-2 pl-4">
          <p className="label min-w-0 flex-1 truncate" title={plain(legible(moved))}>
            {m.terminal_moved({ name, tree: plain(legible(last(moved))) })}
          </p>
          <Button
            variant="ghost"
            size="sm"
            className="max-md:h-11 pointer-coarse:h-11"
            disabled={start.isPending}
            onClick={() => start.mutate(moved)}
          >
            {m.terminal_new_there()}
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={m.terminal_moved_close()}
            className={cn("text-muted-foreground", small)}
            onClick={() => show(room, { dismissed: moved })}
          >
            <X />
          </Button>
        </div>
      )}
      {shown && (
        // oxlint-disable-next-line react/iframe-missing-sandbox -- a page of Letterati's own
        <iframe
          ref={frame}
          key={now.id}
          src={hrefOf(room, now.id)}
          title={nameOf(now.id)}
          className="block min-h-0 w-full flex-1 border-0 in-data-drawn:pointer-events-none"
        />
      )}
      <Confirm
        open={!!ending}
        title={m.terminal_end_named_ask({ name: ending ? nameOf(ending.id) : "" })}
        text={m.terminal_end_text()}
        yes={m.terminal_end()}
        failed={m.terminal_end_failed()}
        act={() => end(room, ending!.id)}
        close={() => setEnding(undefined)}
      />
    </div>
  )
}

/** The strip may be longer than the pane is wide. */
const inSight = (tab: HTMLElement | null) =>
  tab?.scrollIntoView({ block: "nearest", inline: "nearest" })

/** A place that one can begin in. */
const Tree = ({
  tree: { path, branch },
  recent,
}: {
  tree: { path: string; branch: string }
  recent: boolean
}) => (
  <>
    <GitBranch className="size-4 shrink-0 text-muted-foreground" />
    <span className="grid min-w-0 flex-1">
      <span className="ui truncate">{plain(branch || legible(last(path)))}</span>
      <Path className="caption text-muted-foreground">{legible(path)}</Path>
    </span>
    {recent && (
      <span className="caption shrink-0 text-muted-foreground">{m.terminal_recent()}</span>
    )}
  </>
)
