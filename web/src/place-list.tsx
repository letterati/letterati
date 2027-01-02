// The roles of a list beside a box that keeps the keyboard; no element has them.
/* oxlint-disable jsx-a11y/prefer-tag-over-role */
import { cn } from "cn"
import {
  ArrowUp,
  Check,
  CornerDownLeft,
  Folder,
  GitBranch,
  House,
  Plus,
  SquareTerminal,
} from "lucide-react"
import { type KeyboardEvent, type ReactNode, useEffect, useId, useRef, useState } from "react"

import { isMissing, useDirectories } from "@/lib/coding"
import { touch } from "@/lib/look"
import { last } from "@/lib/path"
import { above, type Place, read, rowsOf, shorter } from "@/lib/directories"
import { plain } from "@/lib/plain"
import { homely, isAsleep, isThere } from "@/lib/spaces"
import { m } from "@/paraglide/messages"
import type { Space } from "@rpc/letterati/v1/spaces_pb"
import { Button } from "@/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"

interface Row {
  key: string
  act(): void
  /** What the box has once one goes into it. */
  fill?: string
  disabled?: boolean
  icon: ReactNode
  name: string
  /** What is done with it, and not what it is called. */
  does?: boolean
  path?: string
  end?: ReactNode
}

/** Chooses where to work: one box, in which words find a directory of late on any machine,
 * and a path goes through one. Nothing is chosen before a row is, so that half a path never
 * counts as a directory, and a new one is made only by who asks for that. */
export function PlaceList({
  spaces,
  recent,
  shell,
  current,
  choose,
}: {
  /** Those one may work in. */
  spaces: Space[]
  recent: Place[]
  /** Where the terminal beside the page is. */
  shell?: Place
  current?: Place
  choose(place: Place, create: boolean): void
}) {
  const id = useId()
  const box = useRef<HTMLInputElement>(null)
  const [typed, setTyped] = useState("")
  const [spaceId, setSpaceId] = useState(
    () => (spaces.find((s) => s.id === current?.spaceId) ?? spaces.find(isThere))?.id ?? "",
  )
  const isCurrent = (place: Place) =>
    place.spaceId === current?.spaceId && place.directory === current.directory
  // Whoever went somewhere in the terminal means to work there. At home it only began.
  const went =
    shell &&
    !isCurrent(shell) &&
    shell.directory !== spaces.find((s) => s.id === shell.spaceId)?.machine?.home
      ? shell
      : undefined
  const [moved, setAt] = useState<number>()
  const at = moved ?? (went ? 0 : Math.max(0, recent.findIndex(isCurrent)))
  const sought = read(typed)
  const path = "parent" in sought ? sought : undefined
  const space = spaces.find((s) => s.id === spaceId)
  const name = plain(space?.place?.name ?? "")
  const can = !!path && !!space && isThere(space)
  const all = useDirectories(spaceId, path?.parent ?? "", "", can)
  // Where there are more than one listing has, those that begin with what is typed are
  // asked for.
  const narrow = can && !!path?.part && !!all.data?.more && !all.isPlaceholderData
  const some = useDirectories(spaceId, path?.parent ?? "", path?.part ?? "", narrow)
  const listed = narrow ? some : all

  // On a phone the keyboard would lie over half of it.
  useEffect(() => {
    if (!touch) box.current?.focus({ preventScroll: true })
  }, [])

  function type(text: string) {
    setTyped(text)
    setAt(0)
    if (!touch) box.current?.focus()
  }

  const groups: { label?: string; rows: Row[] }[] = []
  let note: ReactNode
  if ("words" in sought) {
    const words = sought.words.toLowerCase()
    const spaceOf = (place: Place) => spaces.find((s) => s.id === place.spaceId)
    const fits = (place: Place) =>
      [place.directory, spaceOf(place)?.place?.name ?? ""].some((text) =>
        text.toLowerCase().includes(words),
      )
    if (went && fits(went))
      groups.push({
        label: m.coding_directory_terminal(),
        rows: [
          {
            key: "shell",
            act: () => choose(went, false),
            icon: <SquareTerminal />,
            name: last(went.directory),
            path: homely(above(went.directory), spaceOf(went)),
          },
        ],
      })
    const found = recent.filter(
      (place) =>
        fits(place) && (place.spaceId !== went?.spaceId || place.directory !== went.directory),
    )
    if (found.length > 0)
      groups.push({
        label: m.coding_recent(),
        rows: found.map((place) => {
          const on = spaceOf(place)
          return {
            key: `${place.spaceId} ${place.directory}`,
            disabled: !on || !isThere(on),
            act: () => choose(place, false),
            icon: <Folder />,
            name: last(place.directory),
            path: homely(above(place.directory), on),
            end: (
              <>
                {spaces.length > 1 && <Small>{plain(on?.place?.name ?? "")}</Small>}
                {isCurrent(place) && <Check className="text-primary" />}
              </>
            ),
          }
        }),
      })
    else if (words) note = m.coding_directory_not_recent()
    groups.push({
      label: groups.length > 0 || words ? m.coding_directory_others() : undefined,
      rows: spaces.map((s) => ({
        key: s.id,
        disabled: !isThere(s),
        act: () => {
          setSpaceId(s.id)
          type("~/")
        },
        icon: <House />,
        name: "~",
        end: (
          <Small>
            {plain(s.place?.name ?? "")}
            {!isThere(s) && ` · ${m.coding_not_connected()}`}
          </Small>
        ),
      })),
    })
  } else if (!can) note = m.coding_directory_away({ space: name })
  else if (listed.data) {
    const { data } = listed
    // While the next one is read, the last is there to be looked at.
    const old = listed.isPlaceholderData
    const rows = rowsOf(data, sought).map((row): Row => {
      switch (row.kind) {
        case "here":
          return {
            key: `here ${row.directory}`,
            disabled: old,
            act: () => choose({ spaceId, directory: row.directory }, false),
            icon: <Check className="text-primary" />,
            name: m.coding_directory_here(),
            does: true,
            path: homely(row.directory, space),
          }
        case "up":
          return {
            key: "up",
            disabled: old,
            fill: row.fill,
            act: () => type(row.fill),
            icon: <ArrowUp />,
            name: "..",
          }
        case "in":
          return {
            key: `in ${row.name}`,
            fill: row.fill,
            act: () => type(row.fill),
            icon: <Folder />,
            name: row.name,
            end: row.repository && (
              <>
                <span className="sr-only">{m.coding_directory_repository()}</span>
                <GitBranch />
              </>
            ),
          }
        case "new":
          return {
            key: `new ${row.directory}`,
            disabled: old,
            act: () => choose({ spaceId, directory: row.directory }, true),
            icon: <Plus className="text-primary" />,
            name: m.coding_directory_new({ name: plain(row.name) }),
            does: true,
            path: homely(above(row.directory), space),
          }
      }
    })
    groups.push({ rows })
    if (data.more) note = m.coding_directory_more({ count: data.directories.length })
  } else if (listed.error)
    note = isMissing(listed.error) ? m.coding_directory_missing() : m.coding_directory_failed()
  else
    note =
      space && isAsleep(space) ? m.coding_starting({ space: name }) : m.coding_directory_reads()

  const rows = groups.flatMap((g) => g.rows)
  const now = Math.min(at, rows.length - 1)
  const row = rows[now]
  const idOf = (i: number) => `${id}-${i}`
  const meant = row?.key
  useEffect(() => {
    if (meant) document.getElementById(`${id}-${now}`)?.scrollIntoView({ block: "nearest" })
  }, [id, now, meant])

  function press(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing) return
    const { key, currentTarget: input } = event
    const go = (act: () => void) => {
      event.preventDefault()
      act()
    }
    if (key === "ArrowDown") go(() => setAt(Math.min(rows.length - 1, now + 1)))
    else if (key === "ArrowUp") go(() => setAt(Math.max(0, now - 1)))
    else if (key === "Enter") go(() => row && !row.disabled && row.act())
    else if (key === "Tab" && !event.shiftKey && row?.fill) {
      // Not on to the next thing in what has opened.
      event.stopPropagation()
      go(() => type(row.fill!))
    } else if (key === "Backspace") {
      const end = input.selectionStart === typed.length && input.selectionEnd === typed.length
      const rest = end ? shorter(typed) : undefined
      if (rest !== undefined) go(() => type(rest))
    }
  }

  let count = 0
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex shrink-0 items-center gap-1 border-b px-2 py-1.5">
        {path && space && (
          <DropdownMenu>
            <DropdownMenuTrigger
              disabled={spaces.length < 2}
              render={
                <Button
                  variant="secondary"
                  size="sm"
                  className="max-w-2/5 font-normal disabled:opacity-100 max-md:h-9"
                />
              }
            >
              <span className="sr-only">{m.coding_space()}</span>
              <span className="truncate">{name}</span>
            </DropdownMenuTrigger>
            <DropdownMenuContent className="min-w-48" finalFocus={touch ? undefined : box}>
              <DropdownMenuRadioGroup
                value={spaceId}
                onValueChange={(next: string) => {
                  setSpaceId(next)
                  type("~/")
                }}
              >
                {spaces.map((s) => (
                  <DropdownMenuRadioItem
                    key={s.id}
                    value={s.id}
                    disabled={!isThere(s)}
                    closeOnClick
                    className="pointer-coarse:min-h-11"
                  >
                    {plain(s.place?.name ?? "")}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuContent>
          </DropdownMenu>
        )}
        <input
          ref={box}
          role="combobox"
          aria-label={m.coding_directory()}
          aria-expanded
          aria-controls={`${id}-list`}
          aria-autocomplete="list"
          aria-activedescendant={row && idOf(now)}
          placeholder={m.coding_directory_search()}
          autoCapitalize="none"
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          enterKeyHint="go"
          value={typed}
          onChange={(event) => {
            setTyped(event.target.value)
            setAt(0)
          }}
          onKeyDown={press}
          className={cn(
            "h-8 min-w-0 flex-1 bg-transparent px-1 outline-none placeholder:text-muted-foreground max-md:h-11",
            path ? "code" : "ui",
          )}
        />
      </div>
      <div
        id={`${id}-list`}
        role="listbox"
        aria-label={m.coding_directory()}
        className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-1.5"
      >
        {groups.map((group, g) => (
          <div key={group.label ?? g} role="group" aria-label={group.label}>
            {group.label && (
              <p aria-hidden className="label px-2.5 pt-2 pb-1 text-muted-foreground">
                {group.label}
              </p>
            )}
            {group.rows.map((one) => {
              const i = count++
              const on = i === now
              return (
                // The box keeps the keyboard, and says which of them is meant.
                // oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/interactive-supports-focus
                <div
                  key={one.key}
                  id={idOf(i)}
                  role="option"
                  aria-selected={on}
                  aria-disabled={one.disabled || undefined}
                  onMouseDown={(event) => event.preventDefault()}
                  onMouseMove={() => !on && setAt(i)}
                  onClick={() => !one.disabled && one.act()}
                  className={cn(
                    "ui flex min-h-9 cursor-default items-center gap-2 px-2.5 py-1 max-md:min-h-11 [&_svg]:size-4 [&_svg]:shrink-0 [&_svg:not(.text-primary)]:text-muted-foreground",
                    on && "bg-accent",
                    one.disabled && "opacity-50",
                  )}
                >
                  {one.icon}
                  <span className={cn("max-w-3/5 shrink-0 truncate", one.does && "ui-strong")}>
                    {plain(one.name)}
                  </span>
                  {/* Of a long one the end tells more. */}
                  <span
                    dir="rtl"
                    className="label min-w-0 flex-1 truncate text-left text-muted-foreground"
                  >
                    <bdi>{one.path && plain(one.path)}</bdi>
                  </span>
                  {one.end}
                  {on && one.does && !one.disabled && (
                    <CornerDownLeft aria-hidden className="max-md:hidden" />
                  )}
                </div>
              )
            })}
          </div>
        ))}
        {note && <output className="label block px-2.5 py-2 text-muted-foreground">{note}</output>}
      </div>
    </div>
  )
}

const Small = ({ children }: { children: ReactNode }) => (
  <span className="label max-w-2/5 shrink-0 truncate text-muted-foreground">{children}</span>
)
