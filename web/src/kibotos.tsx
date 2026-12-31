import { type SubmitEvent, useEffect, useId, useRef, useState } from "react"

import { locale } from "@/lib/look"
import { api, refusal, useAccount, useAct, useZones } from "@/lib/spaces"
import { Actions, Outside, Why } from "@/models"
import { Card, lineOf } from "@/page"
import { m } from "@/paraglide/messages"
import {
  ConnectionProblem_Kind as Problem,
  FirstMachine,
  type ListSpacesResponse,
  SpaceError_Kind as Refusal,
} from "@rpc/letterati/v1/spaces_pb"
import { PlaceForm, Text } from "@/space-place"
import { Button } from "@/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** What Kibotos says of its keys, in the languages it says it in. */
const keyPage = () =>
  `https://docs.kibo.to/${locale.get() === "zh-Hans" ? "zh" : "en"}/docs/docs/authentication/`
const dashboard = "https://dash.kibo.to"

/** The account with Kibotos Cloud, and whether a new agent gets a machine there. */
export function KibotosPart({
  spaces: { spaces, containers, firstMachine },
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
        {connected && <First containers={containers} now={firstMachine} />}
      </fieldset>
    </Card>
  )
}

function Key({ close }: { close(): void }) {
  const id = useId()
  const field = useRef<HTMLInputElement>(null)
  const [apiKey, setKey] = useState("")
  const enter = useAct(() => api.setKibotosAccount({ apiKey }))

  useEffect(() => field.current?.focus(), [])

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (!apiKey.trim()) return field.current?.focus()
    enter.mutate(undefined, { onSuccess: close })
  }

  return (
    <form onSubmit={submit} className="grid gap-4 px-4.5 pt-1 pb-3.5">
      <Field>
        <div className="flex items-baseline justify-between gap-4">
          <FieldLabel htmlFor={id}>{m.key_label()}</FieldLabel>
          <Outside href={keyPage()}>{m.key_get()}</Outside>
        </div>
        <Input
          ref={field}
          id={id}
          type="password"
          autoComplete="off"
          value={apiKey}
          onChange={(e) => {
            setKey(e.target.value)
            if (enter.error) enter.reset()
          }}
          aria-describedby={`${id}-note`}
          className="code max-md:h-11"
        />
        <FieldDescription id={`${id}-note`}>{m.kibotos_needs()}</FieldDescription>
      </Field>
      {enter.error && <Why reason={refusal(enter.error)} />}
      <Actions>
        <Button type="submit" className="max-md:h-11" disabled={enter.isPending}>
          {enter.isPending ? m.key_checking() : m.provider_connect()}
        </Button>
        <Button variant="ghost" className="max-md:h-11" onClick={close}>
          {m.provider_not_now()}
        </Button>
      </Actions>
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

function First({ containers, now }: { containers: boolean; now: FirstMachine }) {
  const id = useId()
  const choose = useAct((firstMachine: FirstMachine) => api.setFirstMachine({ firstMachine }))
  const chosen = choose.isPending ? choose.variables : now
  const none = !containers && chosen === FirstMachine.CONTAINER
  return (
    <div className={lineOf}>
      <div className="min-w-0">
        <div id={id}>{m.kibotos_first()}</div>
        <div className="remark text-pretty text-muted-foreground">
          {containers ? m.kibotos_first_text() : m.kibotos_no_containers()}
        </div>
      </div>
      <ToggleGroup
        aria-labelledby={id}
        variant="outline"
        // Where there are no containers, there is none to stand as chosen.
        value={none ? [] : [String(chosen)]}
        // Pressing the chosen one again would leave none.
        onValueChange={([next]) => next && choose.mutate(Number(next))}
      >
        <ToggleGroupItem
          value={String(FirstMachine.CONTAINER)}
          disabled={!containers}
          className="max-md:h-11"
        >
          {m.space_container()}
        </ToggleGroupItem>
        <ToggleGroupItem value={String(FirstMachine.KIBOTOS)} className="max-md:h-11">
          {m.kibotos()}
        </ToggleGroupItem>
      </ToggleGroup>
      {choose.error && <Why reason={refusal(choose.error)} />}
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
