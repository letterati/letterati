import { Code, ConnectError } from "@connectrpc/connect"
import { useMutation } from "@tanstack/react-query"
import { BellPlus } from "lucide-react"
import { useId } from "react"

import {
  api,
  forget,
  hindrance,
  localDevice,
  refresh,
  register,
  useNotifications,
  useReady,
} from "@/lib/notifications"
import { useAwayMinutes } from "@/lib/presence"
import { setSystemIdle, useSystemIdle } from "@/lib/system-idle"
import { Why } from "@/models"
import { Named } from "@/named"
import { Options } from "@/options"
import { Card, Line, lineOf } from "@/page"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import { DropdownMenuItem } from "@/ui/dropdown-menu"
import { ListPasskeysResponse_Standing as Standing } from "@rpc/letterati/v1/auth_pb"
import {
  type GetNotificationsResponse,
  type NotificationDevice,
  PushResult,
} from "@rpc/letterati/v1/notifications_pb"

/** What went wrong, in the browser or in the core. */
function explain(error: unknown) {
  if (error instanceof DOMException)
    return error.name === "NotAllowedError"
      ? m.notifications_denied()
      : m.notifications_browser({ name: error.name })
  switch (ConnectError.from(error).code) {
    case Code.Aborted:
      return m.notifications_changed()
    case Code.ResourceExhausted:
      return m.notifications_too_soon()
    case Code.InvalidArgument:
      return m.notifications_refused()
    default:
      return m.models_failed()
  }
}

/** When the user counts as away, and the browsers that tell them then of what agents say. */
export function Notifications() {
  const id = useId()
  const { data, error } = useNotifications()
  /** Does one thing after another, and has what it returns said. */
  const act = useMutation({
    mutationFn: async (does: () => Promise<string | undefined>) => await does(),
    onSettled: refresh,
  })
  const device = data?.devices.find((d) => d.id === localDevice())
  const works = data?.standing === Standing.READY
  const ready = useReady(works ? data.publicKey : undefined, device)
  const hindered = hindrance() ?? (ready?.failed ? "unready" : undefined)
  const registered = device?.valid && device.thisLogin && ready?.subscribed
  // Until it is known whether this browser is registered, there is nothing to press.
  const registration = works && !hindered && !registered ? ready?.registration : undefined
  const add = registration && (
    <Button
      variant="outline"
      className="max-md:h-11"
      disabled={act.isPending}
      onClick={() => act.mutate(register(registration, data!.publicKey, device))}
    >
      {!device && <BellPlus />}
      {device ? m.notifications_again() : m.notifications_add()}
    </Button>
  )
  return (
    <section aria-labelledby={id} className="grid grid-cols-[minmax(0,1fr)] gap-3">
      <h2 id={id} className="ui-strong">
        {m.notifications_title()}
      </h2>
      <Card>
        <Away busy={act.isPending} set={(minutes) => act.mutate(() => setAway(minutes))} />
        <SystemIdle />
        {data?.devices.map((one) => (
          <Device
            key={one.id}
            device={one}
            here={one === device}
            busy={act.isPending}
            again={one === device && add}
            act={act.mutate}
          />
        ))}
        {data && (!works || hindered) && (
          <div className={lineOf}>
            {works ? <Hindered by={hindered!} /> : <Missing of={data} />}
          </div>
        )}
        {add && !device && (
          <div className={lineOf}>
            <span className="text-muted-foreground">
              {data?.devices.length === 0 && m.notifications_none()}
            </span>
            {add}
          </div>
        )}
      </Card>
      {error && !data && <Why reason={{ text: m.notifications_failed() }} />}
      {act.error && <Why reason={{ text: explain(act.error) }} />}
      {act.data && <output className="ui text-muted-foreground">{act.data}</output>}
    </section>
  )
}

const setAway = async (minutes: number) => void (await api.setAwayMinutes({ minutes }))

function Away({ busy, set }: { busy: boolean; set(minutes: number): void }) {
  const label = m.notifications_away()
  return (
    <Line label={label} note={m.notifications_away_note()}>
      <span className="ml-auto">
        <Options
          label={label}
          value={String(useAwayMinutes())}
          options={["10", "15"].map((n) => [n, m.notifications_minutes({ minutes: n })] as const)}
          onChange={(next) => busy || set(Number(next))}
        />
      </span>
    </Line>
  )
}

/** Only browsers with Chromium can tell, and in the others there is nothing to choose. */
function SystemIdle() {
  const { on, standing } = useSystemIdle()
  if (standing === "unsupported") return null
  const note = {
    ready: undefined,
    denied: m.notifications_idle_denied(),
    failed: m.notifications_idle_failed(),
  }[standing]
  const label = m.notifications_idle()
  return (
    <Line label={label} note={note}>
      <Options
        label={label}
        value={on && standing === "ready" ? "on" : "off"}
        options={onOff()}
        onChange={(next) => void setSystemIdle(next === "on")}
      />
    </Line>
  )
}

const onOff = () =>
  [
    ["on", m.settings_sound_on()],
    ["off", m.settings_sound_off()],
  ] as const

function Device({
  device: { id, revision, name, platform, enabled, valid, lastResult },
  here,
  busy,
  again,
  act,
}: {
  device: NotificationDevice
  here: boolean
  busy: boolean
  /** What registers it anew, if it is this one and has to be. */
  again: React.ReactNode
  act(does: () => Promise<string | undefined>): void
}) {
  const ref = { id, revision }
  const last = {
    [PushResult.UNSPECIFIED]: undefined,
    [PushResult.ACCEPTED]: undefined,
    [PushResult.GONE]: undefined,
    [PushResult.BUSY]: m.notifications_last_busy(),
    [PushResult.UNKNOWN]: m.notifications_last_unknown(),
    [PushResult.REFUSED]: m.notifications_last_refused(),
  }[lastResult]
  const about = [
    here && m.notifications_here(),
    platform !== name && platform,
    // The browser may have lost what the core still takes for good.
    valid && !again ? last : m.notifications_invalid(),
  ]
  return (
    <Named
      name={name}
      about={about.filter((one) => !!one) as string[]}
      label={m.notifications_name()}
      ask={m.notifications_delete_ask({ name })}
      busy={busy}
      rename={async (to) => {
        await api.changeDevice({ ...ref, name: to })
        await refresh()
      }}
      remove={() =>
        act(async () => {
          await api.deleteDevice(ref)
          if (here) await forget()
          return undefined
        })
      }
      more={
        valid && (
          <DropdownMenuItem
            onClick={() =>
              act(async () => {
                const { result } = await api.testDevice(ref)
                return result === PushResult.ACCEPTED
                  ? m.notifications_test_accepted({ name })
                  : m.notifications_test_failed({ name })
              })
            }
          >
            {m.notifications_test()}
          </DropdownMenuItem>
        )
      }
    >
      {again ||
        (valid && (
          <Options
            label={m.notifications_receive({ name })}
            value={enabled ? "on" : "off"}
            options={onOff()}
            onChange={(next) =>
              busy ||
              act(async () => void (await api.changeDevice({ ...ref, enabled: next === "on" })))
            }
          />
        ))}
    </Named>
  )
}

/** Why there are none at this address. */
function Missing({ of: { standing, publicUrl } }: { of: GetNotificationsResponse }) {
  if (standing === Standing.ELSEWHERE)
    return (
      <p className="py-1 text-pretty text-muted-foreground">
        {m.notifications_elsewhere()}
        <a
          href={`${publicUrl}/settings`}
          className="block wrap-anywhere text-primary underline underline-offset-3 max-md:py-3"
        >
          {publicUrl}
        </a>
      </p>
    )
  return (
    <p className="py-1 text-pretty text-muted-foreground">
      {standing === Standing.NO_PUBLIC_URL
        ? m.notifications_no_url()
        : m.notifications_unsuitable_url()}
    </p>
  )
}

/** Why there are none in this browser. */
function Hindered({ by }: { by: NonNullable<ReturnType<typeof hindrance>> | "unready" }) {
  const why = {
    "home-screen": m.notifications_home_screen,
    unsupported: m.notifications_unsupported,
    denied: m.notifications_denied,
    unready: m.notifications_unready,
  }[by]
  return <p className="py-1 text-pretty text-muted-foreground">{why()}</p>
}
