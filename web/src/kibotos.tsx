import { cn } from "cn"
import { type SubmitEvent, useEffect, useId, useRef, useState } from "react"

import { KeyField } from "@/key-field"
import { locale } from "@/lib/look"
import { api, refusal, useAccount, useAct, useZones } from "@/lib/spaces"
import { Actions, Outside, Why } from "@/models"
import { Card, lineOf } from "@/page"
import { m } from "@/paraglide/messages"
import {
  ConnectionProblem_Kind as Problem,
  type ListSpacesResponse,
  SpaceError_Kind as Refusal,
} from "@rpc/letterati/v1/spaces_pb"
import { PlaceForm, Text } from "@/space-place"
import { Button } from "@/ui/button"
import { FieldLabel } from "@/ui/field"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** What Kibotos says of its keys, in the languages it says it in. */
const keyPage = () =>
  `https://docs.kibo.to/${locale.get() === "zh-Hans" ? "zh" : "en"}/docs/docs/authentication/`
const dashboard = "https://dash.kibo.to"

/** The account with Kibotos Cloud. */
export function KibotosPart({
  spaces: { spaces },
  wanted,
  changed,
}: {
  spaces: ListSpacesResponse
  /** The page was opened to change the key. */
  wanted: boolean
  changed(): void
}) {
  const { data } = useAccount()
  const [open, setOpen] = useState<"key" | "disconnect" | undefined>(wanted ? "key" : undefined)
  function close() {
    setOpen(undefined)
    if (wanted) changed()
  }
  if (!data) return null
  const connected = !!data.connectedAt
  // Nobody asks about the key itself: a machine finds it out.
  const refused = spaces.some((s) => s.problem?.kind === Problem.API_KEY)
  return (
    <Card>
      <fieldset aria-label={m.kibotos()} className="min-w-0">
        <div className={lineOf}>
          <div className="min-w-0">
            <div>{m.kibotos()}</div>
            <div className="remark text-pretty text-muted-foreground">
              {!connected ? (
                m.kibotos_about()
              ) : refused ? (
                <span className="text-stuck">{m.space_api_key()}</span>
              ) : (
                <span className="text-done">{m.provider_connected()}</span>
              )}
            </div>
          </div>
          {!open && (
            <Actions>
              {connected && (
                <Button variant="ghost" className="max-md:h-11" onClick={() => setOpen("key")}>
                  {m.provider_change()}
                </Button>
              )}
              <Button
                variant="outline"
                className="max-md:h-11"
                onClick={() => setOpen(connected ? "disconnect" : "key")}
              >
                {connected ? m.provider_disconnect() : m.provider_connect()}
              </Button>
            </Actions>
          )}
        </div>
        {open === "key" && <Key close={close} />}
        {open === "disconnect" && (
          <Disconnect spaces={data.spaces} leaving={data.leaving} close={close} />
        )}
        {connected && !open && data.leaving > 0 && (
          <p className="ui px-4.5 pb-3.5 text-pretty text-muted-foreground">
            {m.kibotos_leaving({ count: data.leaving })}
          </p>
        )}
      </fieldset>
    </Card>
  )
}

export function Key({
  close,
}: {
  /** Without it there is only the key, and the button beside it. */
  close?(): void
}) {
  const field = useRef<HTMLInputElement>(null)
  const [apiKey, setKey] = useState("")
  const enter = useAct(() => api.setKibotosAccount({ apiKey }))

  useEffect(() => field.current?.focus(), [])

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (!apiKey.trim()) return field.current?.focus()
    enter.mutate(undefined, { onSuccess: close })
  }

  const button = (
    <Button
      type="submit"
      variant={close ? "default" : "outline"}
      className="max-md:h-11"
      disabled={enter.isPending}
    >
      {enter.isPending ? m.key_checking() : m.provider_connect()}
    </Button>
  )
  return (
    <form onSubmit={submit} className={cn("grid gap-4", close && "px-4.5 pt-1 pb-3.5")}>
      <KeyField
        ref={field}
        label={m.key_label()}
        page={keyPage()}
        note={m.kibotos_needs()}
        value={apiKey}
        set={(next) => {
          setKey(next)
          if (enter.error) enter.reset()
        }}
        button={!close && button}
      />
      {enter.error && <Why reason={refusal(enter.error)} />}
      {close && (
        <Actions>
          {button}
          <Button variant="ghost" className="max-md:h-11" onClick={close}>
            {m.provider_not_now()}
          </Button>
        </Actions>
      )}
    </form>
  )
}

/** Machines that cannot be confirmed as deleted would be left without anybody who
 * knows of them. So the user is told how many there are, and where. */
function Disconnect({
  spaces,
  leaving,
  close,
}: {
  spaces: number
  leaving: number
  close(): void
}) {
  const remove = useAct(() => api.removeKibotosAccount({ givenUp: leaving }))
  return (
    <div className="grid gap-3 px-4.5 pt-1 pb-3.5">
      <p className="ui text-pretty">
        {spaces > 0
          ? m.kibotos_used({ count: spaces })
          : leaving > 0
            ? m.kibotos_give_up({ count: leaving })
            : m.provider_disconnect_key()}
      </p>
      {spaces === 0 && leaving > 0 && (
        <p>
          <Outside href={dashboard}>{m.kibotos_dashboard()}</Outside>
        </p>
      )}
      {remove.error && <Why reason={refusal(remove.error)} />}
      <Actions>
        {spaces === 0 && (
          <Button
            variant="destructive"
            className="max-md:h-11"
            disabled={remove.isPending}
            onClick={() => remove.mutate(undefined, { onSuccess: close })}
          >
            {leaving > 0
              ? m.kibotos_give_up_yes()
              : m.provider_disconnect_yes({ provider: m.kibotos() })}
          </Button>
        )}
        <Button variant="ghost" className="max-md:h-11" onClick={close}>
          {m.provider_keep()}
        </Button>
      </Actions>
    </div>
  )
}

export interface NewMachine {
  name: string
  zone: string
  size: { cpus: number; memoryMib: number; diskMib: number }
}

/** What a machine has that nobody chose a size for. */
const usual = { cpus: "2", memory: "4", disk: "20" }

/** A whole number of them; what is none, the core refuses. */
const whole = (text: string) => (/^[1-9]\d{0,4}$/.test(text.trim()) ? Number(text) : -1)

/** A new machine needs only a name. */
export function AddKibotos({
  change: { mutate, reset, error, isPending },
  close,
}: {
  change: { mutate(to: NewMachine): void; reset(): void; error: unknown; isPending: boolean }
  close(): void
}) {
  const [more, setMore] = useState(false)
  const [zone, setZone] = useState("")
  const [size, setSize] = useState(usual)
  const badSize = !!error && refusal(error).kind === Refusal.SIZE
  const number = (what: keyof typeof usual, label: string) => (
    <Text
      label={label}
      value={size[what]}
      set={(value) => {
        setSize({ ...size, [what]: value })
        if (error) reset()
      }}
      inputMode="numeric"
      aria-invalid={(badSize && whole(size[what]) < 0) || undefined}
    />
  )
  return (
    <PlaceForm
      named
      change={{
        mutate: ({ name }) =>
          mutate({
            name,
            zone,
            size: {
              cpus: whole(size.cpus),
              memoryMib: whole(size.memory) * 1024,
              diskMib: whole(size.disk) * 1024,
            },
          }),
        reset,
        error,
        isPending,
      }}
      yes={m.space_container_new()}
      no={m.space_container_not_now()}
      close={close}
    >
      {more ? (
        <>
          <Zones chosen={zone} choose={setZone} />
          <div className="grid grid-cols-3 items-end gap-4">
            {number("cpus", m.kibotos_cpus())}
            {number("memory", m.kibotos_memory())}
            {number("disk", m.kibotos_disk())}
          </div>
          <p className="remark text-pretty text-muted-foreground">{m.kibotos_later()}</p>
        </>
      ) : (
        <Button
          variant="ghost"
          className="-ml-2.5 justify-self-start text-muted-foreground max-md:h-11"
          onClick={() => setMore(true)}
        >
          {m.kibotos_more()}
        </Button>
      )}
      <p className="ui text-pretty text-muted-foreground">{m.kibotos_new_text()}</p>
    </PlaceForm>
  )
}

/** Where to make it. Without a choice Kibotos takes the usual one. */
function Zones({ chosen, choose }: { chosen: string; choose(zone: string): void }) {
  const id = useId()
  const { data, error } = useZones()
  if (error) return <Why reason={refusal(error)} />
  if (!data) return <output className="ui text-muted-foreground">{m.kibotos_zone_loading()}</output>
  const now = chosen || data.zones.find((z) => z.default)?.id
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
      <FieldLabel id={id}>{m.kibotos_zone()}</FieldLabel>
      <ToggleGroup
        aria-labelledby={id}
        variant="outline"
        className="w-full flex-wrap"
        value={now ? [now] : []}
        onValueChange={([next]) => next && choose(next)}
      >
        {data.zones.map((z) => (
          <ToggleGroupItem
            key={z.id}
            value={z.id}
            disabled={z.closed}
            className="max-w-full max-md:h-11"
          >
            <span className="truncate">{z.name || z.id}</span>
            {z.closed && <span className="label">· {m.kibotos_zone_closed()}</span>}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>
    </div>
  )
}
