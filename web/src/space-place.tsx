import {
  type ComponentProps,
  type ReactNode,
  type SubmitEvent,
  useEffect,
  useId,
  useRef,
  useState,
} from "react"

import { refusal } from "@/lib/spaces"
import { Actions, Why } from "@/models"
import { m } from "@/paraglide/messages"
import { type SpacePlace, SpaceError_Kind as Refusal } from "@rpc/letterati/v1/spaces_pb"
import { Button } from "@/ui/button"
import { Field, FieldError, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"

/** As the core counts it. */
export const longestName = 40

export type Place = Omit<SpacePlace, "$typeName">

/** Where a machine is and what it is called. One that the core makes only has a name. */
export function PlaceForm({
  place,
  named = false,
  change: { mutate, reset, error, isPending },
  yes,
  no,
  close,
  children,
}: {
  /** As it is now; nothing for a new one. */
  place?: Place
  /** It only has a name. */
  named?: boolean
  change: { mutate(place: Place): void; reset(): void; error: unknown; isPending: boolean }
  yes: string
  no: string
  close(): void
  /** Stands below the fields. */
  children?: ReactNode
}) {
  const first = useRef<HTMLInputElement>(null)
  const [host, setHost] = useState(place?.host ?? "")
  const [port, setPort] = useState(String(place?.port ?? 22))
  const [user, setUser] = useState(place?.user ?? "")
  const [name, setName] = useState(place?.name)
  // Until it has a name of its own, a machine is called what its host is. A name has no colon,
  // and an IPv6 address has.
  const byHost = host.trim().replaceAll(":", ".").slice(0, longestName)
  // The core says that this is none.
  const number = /^\d{1,5}$/.test(port.trim()) ? Number(port) : 0
  const moved = !named && place && (host.trim() !== place.host || number !== place.port)

  useEffect(() => first.current?.focus(), [])

  const why = error ? refusal(error) : undefined
  const at = (...kinds: Refusal[]) =>
    kinds.some((kind) => kind === why?.kind) ? why?.text : undefined
  const wrong = {
    host: at(Refusal.HOST),
    port: at(Refusal.PORT),
    user: at(Refusal.USER),
    name: at(Refusal.NAME, Refusal.NAME_TAKEN, Refusal.NAME_RESERVED),
  }
  const typed = (set: (value: string) => void) => (value: string) => {
    set(value)
    if (error) reset()
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    mutate(
      named
        ? { host: "", port: 0, user: "", name: name?.trim() ?? "" }
        : { host, port: number, user, name: name?.trim() || byHost },
    )
  }

  return (
    <form onSubmit={submit} className="grid grid-cols-[minmax(0,1fr)] gap-4">
      {!named && (
        <>
          <div className="grid grid-cols-[minmax(0,1fr)_6rem] items-start gap-4">
            <Text
              ref={first}
              label={m.space_host()}
              value={host}
              set={typed(setHost)}
              wrong={wrong.host}
              inputMode="url"
            />
            <Text
              label={m.space_port()}
              value={port}
              set={typed(setPort)}
              wrong={wrong.port}
              inputMode="numeric"
            />
          </div>
          <Text label={m.space_user()} value={user} set={typed(setUser)} wrong={wrong.user} />
        </>
      )}
      <Text
        ref={named ? first : undefined}
        label={m.space_name()}
        value={name ?? byHost}
        set={typed(setName)}
        wrong={wrong.name}
      />
      {moved && <p className="ui text-caution">{m.space_moved()}</p>}
      {children}
      {why && !Object.values(wrong).some(Boolean) && <Why reason={why} />}
      <Actions>
        <Button type="submit" className="max-md:h-11" disabled={isPending}>
          {yes}
        </Button>
        <Button variant="ghost" className="max-md:h-11" onClick={close}>
          {no}
        </Button>
      </Actions>
    </form>
  )
}

export function Text({
  label,
  set,
  wrong,
  ...input
}: {
  label: string
  set(value: string): void
  /** Why it cannot be this. */
  wrong?: string
} & ComponentProps<typeof Input>) {
  const id = useId()
  return (
    <Field data-invalid={!!wrong || undefined}>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        onChange={(e) => set(e.target.value)}
        aria-invalid={!!wrong || undefined}
        className="max-md:h-11"
        {...input}
      />
      {wrong && <FieldError>{wrong}</FieldError>}
    </Field>
  )
}
