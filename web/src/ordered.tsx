import { cn } from "cn"
import { ArrowDown, ArrowUp, GripVertical, X } from "lucide-react"
import { type PointerEvent, type ReactNode, useId, useLayoutEffect, useRef, useState } from "react"

import { useChange } from "@/lib/models"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

/** Things in the order in which they are taken, which the user sets: models for a use, or
 * the voices of an agent. */
export function Ordered<T>({
  list,
  save,
  keyOf,
  nameOf,
  most = Infinity,
  least = 0,
  full,
  alsoIn,
  renderRow,
  renderAdd,
  renderWhy,
}: {
  list: T[]
  /** `everywhere` is one that is to go out of other lists as well. */
  save(list: T[], everywhere?: T): Promise<unknown>
  /** Tells one from another. */
  keyOf(one: T): string
  nameOf(one: T): string
  /** How many there is room for; without it there is no end. */
  most?: number
  /** How many have to stay in it. */
  least?: number
  /** What to say when there is room for no more. */
  full?: string
  /** What to ask before one is taken out that is in other lists as well, if it is, and what it
   * is called to take it out of this one alone, or of all. */
  alsoIn?(one: T): { ask: string; only: string; all: string } | undefined
  /** What stands in the line of one, before the buttons that move it. `change` makes it
   * another, and says what was done to those who hear the page. */
  renderRow(one: T, placed: T[], change: (to: T, done: string) => void): ReactNode
  /** How to add one, where one can: `id` is for what gets the focus. */
  renderAdd?: Adding<T>["render"]
  /** Says why it could not be changed. */
  renderWhy(error: unknown): ReactNode
}) {
  const id = useId()
  const set = useChange(({ order, everywhere }: { order: T[]; everywhere?: T }) =>
    save(order, everywhere),
  )
  const adding = useChange((to: T) => save([...list, to]))
  const [told, setTold] = useState("")
  // The one that is about to be taken out, once the user says so.
  const [asked, setAsked] = useState<string>()
  // The one that is being dragged, and the order it would leave behind.
  const [held, setHeld] = useState<{ of: T; order: T[] }>()
  const rows = useRef<HTMLOListElement>(null)
  // Where the hand goes on once the list is as it was asked to be. What it pressed
  // is moved or gone by then, and with that the focus would be lost.
  const next = useRef<{ list: string; id: string }>(undefined)
  const same = (a: T | undefined, b: T | undefined) =>
    a !== undefined && b !== undefined && keyOf(a) === keyOf(b)
  /** Tells one order from another. */
  const keys = (of: T[]) => of.map(keyOf).join("\n")
  // The rows stay where they are in the page while one is dragged, since one that is
  // moved there lets go of the pointer. Only what is seen follows it.
  const placed = set.isPending ? set.variables.order : list
  const shown = held?.order ?? placed
  useLayoutEffect(() => {
    if (next.current?.list !== keys(placed)) return
    document.getElementById(next.current.id)?.focus()
    next.current = undefined
  })
  // One change at a time: each is made to what the one before it left.
  const busy = set.isPending || adding.isPending

  const change = (order: T[], done: string, everywhere?: T) =>
    set.mutate(
      { order, everywhere },
      { onSuccess: () => setTold(done), onSettled: () => setHeld(undefined) },
    )
  const moved = (order: T[], to: number) =>
    change(order, m.list_moved({ name: nameOf(order[to]!), place: to + 1, count: order.length }))

  function move(at: number, by: 1 | -1) {
    const to = at + by
    if (busy || held || to < 0 || to >= list.length) return
    const order = list.with(at, list[to]!).with(to, list[at]!)
    // At the end of its way only the way back is left.
    const back = to === 0 ? "down" : to === list.length - 1 ? "up" : undefined
    next.current = { list: keys(order), id: `${id}-${to}-${back ?? (by < 0 ? "up" : "down")}` }
    moved(order, to)
  }

  /** The hand goes to what changes nothing, and back to where it came from. */
  function ask(at: number, leave: boolean) {
    if (busy || held) return
    next.current = { list: keys(list), id: `${id}-${at}-${leave ? "keep" : "out"}` }
    setAsked(leave ? keyOf(list[at]!) : undefined)
  }

  function remove(at: number, everywhere?: T) {
    if (busy || held) return
    setAsked(undefined)
    const rest = list.toSpliced(at, 1)
    const after = Math.min(at, rest.length - 1)
    // One that has to stay has nothing to press.
    const none = after < 0 || rest.length <= least
    next.current = { list: keys(rest), id: none ? `${id}-add` : `${id}-${after}-out` }
    change(rest, m.list_removed({ name: nameOf(list[at]!) }), everywhere)
  }

  async function append(to: T) {
    const order = [...list, to]
    // The field goes away with the last one there is room for.
    if (order.length === most) next.current = { list: keys(order), id: `${id}-${list.length}-out` }
    await adding.mutateAsync(to)
    setTold(m.list_added({ name: nameOf(to) }))
  }

  function take(event: PointerEvent, of: T) {
    if (busy || event.button !== 0) return
    event.currentTarget.setPointerCapture(event.pointerId)
    setHeld({ of, order: list })
  }
  function drag(event: PointerEvent) {
    if (!held || busy) return
    const others = held.order.filter((of) => !same(of, held.of))
    // It stands behind all whose middle the pointer has passed.
    const to = others.filter((of) => {
      const line = rows.current!.children[list.findIndex((one) => same(one, of))]
      const { top, height } = line?.getBoundingClientRect() ?? { top: 0, height: 0 }
      return event.clientY > top + height / 2
    }).length
    if (!same(held.order[to], held.of))
      setHeld({ of: held.of, order: others.toSpliced(to, 0, held.of) })
  }
  function drop() {
    if (!held || busy) return
    if (keys(held.order) === keys(list)) return setHeld(undefined)
    moved(
      held.order,
      held.order.findIndex((of) => same(of, held.of)),
    )
  }

  const several = placed.length > 1
  const isFull = placed.length >= most
  const adds = !isFull && renderAdd
  const more = !!adds || isFull || !!set.error
  return (
    <>
      {placed.length > 0 && (
        <ol ref={rows} className={cn("grid", !more && "[&>li:last-child]:border-b-0")}>
          {placed.map((of, i) => {
            const name = nameOf(of)
            const at = shown.findIndex((one) => same(one, of))
            const button = (does: "up" | "down" | "out") => ({
              id: `${id}-${i}-${does}`,
              variant: "ghost" as const,
              size: "icon" as const,
              className: "text-muted-foreground max-md:size-11",
            })
            if (asked === keyOf(of) && placed.length > least) {
              const also = alsoIn?.(of)
              return (
                <li
                  key={keyOf(of)}
                  style={{ order: at }}
                  className="flex min-h-12.25 flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b px-4.5 py-1.5"
                >
                  <p id={`${id}-asked`} className="ui min-w-0 py-1 text-pretty wrap-anywhere">
                    {also?.ask ?? m.list_out_ask({ name })}
                  </p>
                  <div className="flex flex-wrap gap-2">
                    {also ? (
                      <>
                        <Button
                          variant="destructive"
                          className="max-md:h-11"
                          aria-describedby={`${id}-asked`}
                          onClick={() => remove(i)}
                        >
                          {also.only}
                        </Button>
                        <Button
                          variant="destructive"
                          className="max-md:h-11"
                          aria-describedby={`${id}-asked`}
                          onClick={() => remove(i, of)}
                        >
                          {also.all}
                        </Button>
                      </>
                    ) : (
                      <Button
                        variant="destructive"
                        className="max-md:h-11"
                        aria-label={m.list_out({ name })}
                        onClick={() => remove(i)}
                      >
                        {m.list_out_yes()}
                      </Button>
                    )}
                    <Button
                      id={`${id}-${i}-keep`}
                      variant="ghost"
                      className="max-md:h-11"
                      aria-describedby={`${id}-asked`}
                      onClick={() => ask(i, false)}
                    >
                      {m.provider_keep()}
                    </Button>
                  </div>
                </li>
              )
            }
            return (
              <li
                key={keyOf(of)}
                style={{ order: at }}
                className={cn(
                  "flex items-center gap-2 border-b py-1.5 pr-2 pl-4.5 max-md:pr-0.5",
                  several && "pl-1.5 max-md:pl-0",
                  same(of, held?.of) && "bg-muted",
                )}
              >
                {several && (
                  // For a hand alone: whoever cannot drag has the buttons.
                  <span
                    aria-hidden
                    data-grip
                    className="caption flex h-8 shrink-0 cursor-grab touch-none items-center gap-0.5 px-1 text-muted-foreground tabular-nums select-none active:cursor-grabbing max-md:h-11"
                    onPointerDown={(event) => take(event, of)}
                    onPointerMove={drag}
                    onPointerUp={drop}
                    onPointerCancel={() => !busy && setHeld(undefined)}
                  >
                    <GripVertical className="size-4" />
                    <span className="w-2 text-center">{at + 1}</span>
                  </span>
                )}
                {renderRow(of, placed, (to, done) => {
                  if (!busy && !held)
                    set.mutate({ order: list.with(i, to) }, { onSuccess: () => setTold(done) })
                })}
                <div className="flex shrink-0">
                  {several && (
                    <>
                      <Button
                        {...button("up")}
                        aria-label={m.list_up({ name })}
                        disabled={i === 0}
                        onClick={() => move(i, -1)}
                      >
                        <ArrowUp />
                      </Button>
                      <Button
                        {...button("down")}
                        aria-label={m.list_down({ name })}
                        disabled={i === placed.length - 1}
                        onClick={() => move(i, 1)}
                      >
                        <ArrowDown />
                      </Button>
                    </>
                  )}
                  {placed.length > least && (
                    <Button
                      {...button("out")}
                      aria-label={m.list_out({ name })}
                      onClick={() => ask(i, true)}
                    >
                      <X />
                    </Button>
                  )}
                </div>
              </li>
            )
          })}
        </ol>
      )}
      <div className={cn("grid gap-2 px-4.5", more && "py-2.5")}>
        {adds && <Add id={`${id}-add`} placed={placed} add={append} render={adds} />}
        {isFull && <p className="remark text-muted-foreground">{full}</p>}
        {set.error && renderWhy(set.error)}
        <output className="sr-only">{told}</output>
      </div>
    </>
  )
}

interface Adding<T> {
  id: string
  placed: T[]
  add(one: T): Promise<void>
  render(id: string, placed: T[], add: (one: T) => Promise<void>): ReactNode
}

const Add = <T,>({ id, placed, add, render }: Adding<T>) => render(id, placed, add)
