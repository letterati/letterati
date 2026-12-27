import type { Timestamp } from "@bufbuild/protobuf/wkt"
import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useMutation } from "@tanstack/react-query"
import { Link, type LinkProps } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { type ReactNode, useId, useState } from "react"

import { when } from "@/lib/when"
import { Actions, Why } from "@/models"
import { lineOf, pressable } from "@/page"
import { m } from "@/paraglide/messages"
import { Unread } from "@/side-row"
import { Button } from "@/ui/button"
import { Input } from "@/ui/input"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** One of a few, of which one always is once something was chosen. */
export const Choose = <T extends string>({
  label,
  value,
  choices,
  disabled,
  choose,
}: {
  /** The id of what it is called by. */
  label: string
  /** Nothing while it is undecided. */
  value?: T
  choices: [T, string][]
  disabled: boolean
  choose(value: T): void
}) => (
  <ToggleGroup
    aria-labelledby={label}
    variant="outline"
    disabled={disabled}
    value={value === undefined ? [] : [value]}
    // Pressing the chosen one again would leave none.
    onValueChange={([next]) => next && next !== value && choose(next as T)}
  >
    {choices.map(([one, text]) => (
      <ToggleGroupItem key={one} value={one} className="max-md:h-11">
        {text}
      </ToggleGroupItem>
    ))}
  </ToggleGroup>
)

/** Asks once more before something is done. */
export const Ask = ({
  yes,
  busy,
  go,
  close,
  children,
}: {
  yes: string
  busy: boolean
  go(): void
  close(): void
  children: string
}) => (
  <div className="grid gap-3">
    <p role="alert" className="ui text-pretty wrap-anywhere">
      {children}
    </p>
    <Actions>
      <Button className="max-md:h-11" disabled={busy} onClick={go}>
        {yes}
      </Button>
      <Button variant="ghost" className="max-md:h-11" disabled={busy} onClick={close}>
        {m.im_leave()}
      </Button>
    </Actions>
  </div>
)

/** As the core counts it. */
const mostWakes = 500

/** How often somebody can wake an agent. It is kept as soon as one is done with the
 * field. */
export function Limit({
  label,
  wakes,
  keep,
}: {
  label: string
  wakes: number
  /** The page knows the new number once that is done. */
  keep(wakes: number): Promise<unknown>
}) {
  const id = useId()
  // What is typed and not kept yet.
  const [typed, setTyped] = useState<string>()
  const [wrong, setWrong] = useState(false)
  const set = useMutation({ mutationFn: keep })

  function done() {
    if (typed === undefined || set.isPending) return
    const to = Number(typed)
    if (to === wakes) return setTyped(undefined)
    if (to < 1 || to > mostWakes) return setWrong(true)
    set.mutate(to, { onSuccess: () => setTyped(undefined) })
  }

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        done()
      }}
      className="grid gap-1 border-t px-4.5 py-2.5"
    >
      <div className="ui flex min-h-8 items-center justify-between gap-4">
        <label htmlFor={id}>{label}</label>
        <Input
          id={id}
          inputMode="numeric"
          autoComplete="off"
          value={typed ?? String(wakes)}
          onChange={(e) => {
            setTyped(e.target.value.replace(/\D/g, "").slice(0, 4))
            setWrong(false)
            set.reset()
          }}
          onBlur={done}
          aria-invalid={wrong || undefined}
          aria-describedby={wrong ? `${id}-wrong` : undefined}
          className="w-20 shrink-0 text-right tabular-nums max-md:h-11"
        />
      </div>
      {wrong && (
        <p id={`${id}-wrong`} role="alert" className="remark text-stuck">
          {m.contacts_limit_wrong()}
        </p>
      )}
      {set.error && <Why reason={{ text: m.models_failed() }} />}
    </form>
  )
}

/** The rows of those who are not talked with, behind one line. */
export const Folded = ({
  label,
  shown,
  show,
  children,
}: {
  label: string
  shown: boolean
  show(shown: boolean): void
  children: ReactNode
}) => (
  <div className="border-t first:border-t-0">
    <button
      type="button"
      aria-expanded={shown}
      onClick={() => show(!shown)}
      className={cn(lineOf, pressable, "w-full justify-start gap-2 border-t-0")}
    >
      <ChevronRight className={cn("size-4 text-muted-foreground", shown && "rotate-90")} />
      {label}
    </button>
    {shown && <div className="border-t">{children}</div>}
  </div>
)

/** The way to a conversation on a messaging platform, and how it stands with it. */
export const Entry = ({
  sign,
  name,
  about,
  waits,
  unread,
  at,
  ...to
}: Pick<LinkProps, "to" | "params"> & {
  sign: ReactNode
  name: string
  about: string
  /** What the user has to decide, if there is something. */
  waits?: string
  unread: number
  at?: Timestamp
  onClick(): void
}) => (
  <Link {...to} className={cn(lineOf, pressable, "flex-nowrap gap-x-2.5")}>
    {sign}
    <span className="grid min-w-0 flex-1 gap-0.5">
      <span className="truncate">{name}</span>
      <span className="caption truncate text-muted-foreground">{about}</span>
    </span>
    {waits && <Waiting>{waits}</Waiting>}
    <Unread count={unread} />
    <span className="label shrink-0 text-muted-foreground tabular-nums">
      {at && when(timestampMs(at))}
    </span>
    <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
  </Link>
)

/** That something waits for the user to decide it. */
export const Waiting = ({ children }: { children: string }) => (
  <span className="caption shrink-0 bg-waiting px-1.5 py-0.5 text-on-waiting">{children}</span>
)
