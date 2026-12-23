import { useNavigate } from "@tanstack/react-router"
import { type ReactNode, useState } from "react"

import { address } from "@/lib/place"
import { api, isNew, refusal, useAct } from "@/lib/spaces"
import { Actions, Why } from "@/models"
import { Card, lineOf, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { type Space, SpaceState } from "@rpc/letterati/v1/spaces_pb"
import { type Place, PlaceForm } from "@/space-place"
import { Button } from "@/ui/button"

export function SettingsPart({ space }: { space: Space }) {
  const { id: spaceId, enabled, publicKey, hostKeyFingerprint, state } = space
  const [open, setOpen] = useState<"place" | "key" | "delete">()
  const close = () => setOpen(undefined)
  const place = space.place!
  const move = useAct((to: Place) => api.updateSpace({ spaceId, place: to }).then(close))
  const toggle = useAct(() => api.setSpaceEnabled({ spaceId, enabled: !enabled }))
  return (
    <Part title={m.space_settings()}>
      <Card>
        {open === "place" ? (
          <div className="px-4.5 py-3.5">
            <PlaceForm
              place={place}
              change={move}
              yes={m.space_save()}
              no={m.space_leave()}
              close={() => {
                move.reset()
                close()
              }}
            />
          </div>
        ) : (
          <Setting label={place.name} text={address(place)}>
            <Button variant="outline" className="max-md:h-11" onClick={() => setOpen("place")}>
              {m.space_change()}
            </Button>
          </Setting>
        )}
        <Setting label={m.space_connection()} text={m.space_connection_text()}>
          <Button
            variant="outline"
            className="max-md:h-11"
            disabled={toggle.isPending}
            onClick={() => toggle.mutate()}
          >
            {enabled ? m.provider_disconnect() : m.provider_connect()}
          </Button>
          {toggle.error && <Why reason={refusal(toggle.error)} />}
        </Setting>
        {open === "key" ? (
          <Ask
            text={m.space_key_new_text()}
            act={() => api.renewSpaceKey({ spaceId }).then(close)}
            yes={m.space_key_new()}
            no={m.space_leave()}
            close={close}
          />
        ) : (
          <Setting label={m.space_key()} text={<span className="block truncate">{publicKey}</span>}>
            <Button variant="outline" className="max-md:h-11" onClick={() => setOpen("key")}>
              {m.space_key_new()}
            </Button>
          </Setting>
        )}
        {hostKeyFingerprint && state !== SpaceState.CONFIRM_HOST_KEY && (
          <Setting label={m.space_fingerprint()} text={hostKeyFingerprint} />
        )}
        {open === "delete" ? (
          <Delete space={space} close={close} />
        ) : (
          <div className={lineOf}>
            <Button variant="destructive" className="max-md:h-11" onClick={() => setOpen("delete")}>
              {m.space_delete()}
            </Button>
          </div>
        )}
      </Card>
    </Part>
  )
}

const Setting = ({
  label,
  text,
  children,
}: {
  label: string
  text: ReactNode
  children?: ReactNode
}) => (
  <div className={lineOf}>
    <div className="min-w-0 flex-1">
      <div className="wrap-anywhere">{label}</div>
      <div className="caption wrap-anywhere text-muted-foreground">{text}</div>
    </div>
    {children}
  </div>
)

/** Asks before something that cannot be taken back. */
function Ask({
  text,
  act,
  actKey,
  yes,
  doing = yes,
  no,
  close,
}: {
  text: string
  act(): Promise<unknown>
  actKey?: string[]
  yes: string
  /** What the button says meanwhile. */
  doing?: string
  no: string
  close(): void
}) {
  const { mutate, isPending, error } = useAct(act, actKey)
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3 border-t px-4.5 py-3.5">
      <p className="ui text-pretty">{text}</p>
      {error && <Why reason={refusal(error)} />}
      <Actions>
        <Button
          variant="destructive"
          className="max-w-full max-md:h-11"
          disabled={isPending}
          onClick={() => mutate()}
        >
          <span className="truncate">{isPending ? doing : yes}</span>
        </Button>
        <Button variant="ghost" className="max-md:h-11" disabled={isPending} onClick={close}>
          {no}
        </Button>
      </Actions>
    </div>
  )
}

export const deleting = (spaceId: string) => ["delete-space", spaceId]

function Delete({ space, close }: { space: Space; close(): void }) {
  const { id: spaceId, state } = space
  const name = space.place!.name
  const navigate = useNavigate()
  async function act() {
    const { cleaned } = await api.deleteSpace({ spaceId })
    // On a machine that never let the core in, nothing was left.
    const left = cleaned || isNew(space) ? undefined : name
    await navigate({ to: "/admin/spaces", state: { left } })
  }
  return (
    <Ask
      text={
        state === SpaceState.CONNECTED
          ? m.space_delete_text()
          : isNew(space)
            ? m.space_delete_new()
            : m.space_delete_away()
      }
      act={act}
      actKey={deleting(spaceId)}
      yes={m.space_delete_yes({ name })}
      doing={m.space_deleting()}
      no={m.space_keep()}
      close={close}
    />
  )
}

declare module "@tanstack/react-router" {
  interface HistoryState {
    /** The Space just deleted whose machine still has to be freed by hand. */
    left?: string
  }
}
