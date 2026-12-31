import { createFileRoute, Link, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { Search, X } from "lucide-react"
import { type KeyboardEvent, type MouseEvent, useLayoutEffect, useRef, useState } from "react"

import { useAgents } from "@/lib/agents"
import {
  byDay,
  clockOf,
  findRooms,
  leave,
  type Narrowed,
  narrowed,
  piecesOf,
  wasLeft,
  wordsOf,
} from "@/lib/archived"
import { touch } from "@/lib/look"
import { placesOf } from "@/lib/room-list"
import { useArchived } from "@/lib/rooms"
import { Why } from "@/models"
import { Page } from "@/page"
import { m } from "@/paraglide/messages"
import { Faces, faces } from "@/faces"
import { ActionRow } from "@/room-actions"
import { standing, State } from "@/side-row"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { Button } from "@/ui/button"
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from "@/ui/input-group"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

export const Route = createFileRoute("/rooms/archived")({
  component: Archived,
  validateSearch: narrowed,
})

/** Stands for no directory in particular; no key is like it. */
const everywhere = "all"

/** Where a room of before is found again. What one searches with stays while the rooms
 * scroll. */
function Archived() {
  const agents = useAgents()
  const { data, error } = useArchived()
  const search = Route.useSearch()
  const navigate = useNavigate({ from: "/rooms/archived" })
  const box = useRef<HTMLInputElement>(null)
  const scroller = useRef<HTMLDivElement>(null)

  // The words are the page's own while one types, and go into the address before a room is
  // opened, so that one comes back to them. Those of another address are taken over.
  const [typed, setTyped] = useState(search.q ?? "")
  const [seen, setSeen] = useState(search.q)
  if (search.q !== seen) {
    setSeen(search.q)
    setTyped(search.q ?? "")
  }
  const narrow = (next: Narrowed) =>
    navigate({ search: narrowed({ ...next }), replace: true, resetScroll: false })

  const words = wordsOf(typed)
  const { places, of } = placesOf(data ?? [])
  const found = findRooms(data ?? [], words)
  // The last room of a directory may have been put back.
  const within = places.find((p) => p.key === search.in)
  const rooms = within ? found.filter((r) => of.get(r.id) === within) : found

  // Back from a room the list is where it was left. Narrowed to something else it begins
  // at its top.
  const loaded = !!data && !!agents
  const shown = `${typed}\n${search.in ?? ""}`
  const was = useRef<string>(undefined)
  useLayoutEffect(() => {
    if (!loaded || was.current === shown) return
    scroller.current?.scrollTo({ top: was.current === undefined ? wasLeft().top : 0 })
    was.current = shown
  }, [loaded, shown])

  const links = () => [...scroller.current!.querySelectorAll<HTMLElement>("a[data-room]")]
  function onType(e: KeyboardEvent) {
    if (e.nativeEvent.isComposing) return
    if (e.key === "ArrowDown") links()[0]?.focus()
    else if (e.key === "Enter" && words.length > 0) links()[0]?.click()
    else if (e.key === "Escape" && typed) setTyped("")
    else return
    e.preventDefault()
  }
  function onWalk(e: KeyboardEvent) {
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return
    const all = links()
    const at = all.indexOf(document.activeElement as HTMLElement)
    if (at < 0) return
    e.preventDefault()
    if (e.key === "ArrowUp" && at === 0) box.current?.focus()
    else all[at + (e.key === "ArrowDown" ? 1 : -1)]?.focus()
  }

  function open(e: MouseEvent, roomId: string) {
    // Into another tab the link leads by itself.
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    e.preventDefault()
    const now = narrowed({ q: typed, in: search.in })
    leave({ top: scroller.current!.scrollTop, search: now })
    void (async () => {
      if (now.q !== search.q) await narrow(now)
      await navigate({ to: "/rooms/$roomId", params: { roomId }, search: {} })
    })()
  }

  return (
    <Page
      title={m.room_archived()}
      back="/"
      scroller={scroller}
      above={
        !!data?.length && (
          <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
            <InputGroup className="max-md:h-11">
              <InputGroupAddon>
                <Search />
              </InputGroupAddon>
              <InputGroupInput
                ref={box}
                // One is here to look for something. With a finger the keyboard would cover
                // the rooms.
                // oxlint-disable-next-line jsx-a11y/no-autofocus
                autoFocus={!touch}
                value={typed}
                placeholder={m.archived_search()}
                aria-label={m.archived_search()}
                autoCapitalize="none"
                autoComplete="off"
                autoCorrect="off"
                spellCheck={false}
                enterKeyHint="search"
                onChange={(e) => setTyped(e.target.value)}
                onKeyDown={onType}
              />
              {typed && (
                <InputGroupAddon align="inline-end">
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={m.archived_clear()}
                    className="max-md:size-11"
                    onClick={() => {
                      setTyped("")
                      box.current?.focus()
                    }}
                  >
                    <X />
                  </InputGroupButton>
                </InputGroupAddon>
              )}
            </InputGroup>
            {places.length > 1 && (
              <ToggleGroup
                aria-label={m.coding_directory()}
                variant="outline"
                className="w-full flex-wrap max-md:-mx-3.5 max-md:w-auto max-md:flex-nowrap max-md:overflow-x-auto max-md:px-3.5 max-md:[scrollbar-width:none]"
                value={[within?.key ?? everywhere]}
                // Pressing the chosen one again would leave none.
                onValueChange={([next]) =>
                  next && void narrow({ q: typed, in: next === everywhere ? undefined : next })
                }
              >
                <ToggleGroupItem value={everywhere} className="max-md:h-11">
                  {m.archived_everywhere()}
                </ToggleGroupItem>
                {places.map(({ key, name, whole }) => (
                  <ToggleGroupItem
                    key={key}
                    value={key}
                    title={whole}
                    className="max-w-full max-md:h-11"
                  >
                    <span className="truncate">{name}</span>
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            )}
          </div>
        )
      }
    >
      {error && !data && <Why reason={{ text: m.models_failed() }} />}
      {loaded && rooms.length === 0 && (
        <div className="grid justify-items-start gap-3">
          <p className="ui text-muted-foreground">
            {words.length > 0 ? m.archived_not_found() : m.room_archived_none()}
          </p>
          {within && found.length > 0 && (
            <Button
              variant="outline"
              className="max-md:h-11"
              onClick={() => void narrow({ q: typed })}
            >
              {m.archived_elsewhere({ count: found.length })}
            </Button>
          )}
        </div>
      )}
      {loaded && rooms.length > 0 && (
        // The keys are those of the links in it.
        // oxlint-disable-next-line jsx-a11y/no-static-element-interactions
        <div className="-mx-2 grid grid-cols-[minmax(0,1fr)] gap-6" onKeyDown={onWalk}>
          {byDay(rooms).map(({ day, all }) => (
            <section key={day} aria-label={day}>
              <h2 className="label sticky top-0 z-10 bg-background px-2 py-1.5 text-muted-foreground">
                {day}
              </h2>
              {all.map((room) => (
                <Row
                  key={room.id}
                  room={room}
                  agents={agents}
                  words={words}
                  // Under one directory every row would say the same.
                  place={within ? undefined : of.get(room.id)}
                  open={(e) => open(e, room.id)}
                />
              ))}
            </section>
          ))}
        </div>
      )}
    </Page>
  )
}

const row =
  "ui relative flex min-h-10 min-w-0 items-center gap-2.5 px-2 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset max-md:min-h-14 pointer-coarse:min-h-14"

function Row({
  room,
  agents,
  words,
  place,
  open,
}: {
  room: Room
  agents: Agent[]
  words: string[]
  place?: { name: string; whole: string }
  open(e: MouseEvent): void
}) {
  const portrait = <Faces of={faces(room, agents)} />
  return (
    <ActionRow room={room} archived portrait={portrait} className={row}>
      {(topic) => (
        <Link
          data-room
          to="/rooms/$roomId"
          params={{ roomId: room.id }}
          className={cn(row, "group-hover/room:bg-foreground/5 [@media(hover:none)]:pr-12")}
          onClick={open}
        >
          {portrait}
          <span className="flex min-w-0 flex-1 gap-x-4 max-md:flex-col md:items-center">
            <span className="flex min-w-0 flex-1 items-center gap-2.5">
              <span className="truncate">
                {piecesOf(topic, words).map(({ text, found }, at) =>
                  // oxlint-disable-next-line react/no-array-index-key -- they have no other name
                  found ? <Found key={at}>{text}</Found> : text,
                )}
              </span>
              <State {...standing(room)} />
            </span>
            <span className="label flex min-w-0 items-center gap-x-1.5 text-muted-foreground md:gap-x-4">
              {place && (
                <>
                  <span title={place.whole} className="truncate md:max-w-56">
                    {place.name}
                  </span>
                  <span aria-hidden className="md:hidden">
                    ·
                  </span>
                </>
              )}
              <time className="shrink-0 tabular-nums room-used:invisible md:min-w-14 md:text-right">
                {clockOf(room)}
              </time>
            </span>
          </span>
        </Link>
      )}
    </ActionRow>
  )
}

const Found = ({ children }: { children: string }) => (
  <mark className="bg-primary/15 text-inherit">{children}</mark>
)
