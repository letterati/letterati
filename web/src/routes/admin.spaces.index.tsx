import { Seal } from "@letterati/react"
import { createFileRoute, Link, useLocation, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { useState } from "react"

import { Command } from "@/command"
import { useAgents } from "@/lib/agents"
import { address } from "@/lib/place"
import { api, refresh, standing, useAct, useSpaces, useSteady } from "@/lib/spaces"
import { Actions } from "@/models"
import { Card, lineOf, pressable, Page } from "@/page"
import { m } from "@/paraglide/messages"
import type { Space } from "@rpc/letterati/v1/spaces_pb"
import { type Place, PlaceForm } from "@/space-place"
import { forget, Word } from "@/space-state"
import { Button } from "@/ui/button"

export const Route = createFileRoute("/admin/spaces/")({ component: Spaces })

function Spaces() {
  const { data, error } = useSpaces()
  const left = useLocation({ select: (l) => l.state.left })
  const [adding, setAdding] = useState(false)
  return (
    <Page title={m.spaces_title()} back="/admin">
      <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
        {left && (
          <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
            <p className="ui text-pretty text-caution">{m.spaces_left({ name: left })}</p>
            <Command>{forget}</Command>
          </div>
        )}
        {error && !data && <p className="ui text-stuck">{m.spaces_failed()}</p>}
        {!!data?.spaces.length && (
          <Card>
            {data.spaces.map((space) => (
              <Row key={space.id} space={space} />
            ))}
          </Card>
        )}
        {data?.spaces.length === 0 && (
          <p className="ui text-pretty text-muted-foreground">{m.spaces_none()}</p>
        )}
        {data &&
          (adding ? (
            <Card>
              <div className="px-4.5 py-3.5">
                <Add close={() => setAdding(false)} />
              </div>
            </Card>
          ) : (
            <Actions>
              <Button className="max-md:h-11" onClick={() => setAdding(true)}>
                {m.spaces_add()}
              </Button>
            </Actions>
          ))}
      </div>
    </Page>
  )
}

function Row({ space }: { space: Space }) {
  const agents = useAgents()
  const { id, place, grants } = space
  const holders = agents?.filter((a) => grants.some((g) => g.agentId === a.id))
  return (
    <Link
      to="/admin/spaces/$spaceId"
      params={{ spaceId: id }}
      className={cn(lineOf, pressable, "flex-nowrap")}
    >
      <span className="min-w-0 flex-1">
        <span className="block truncate">{place!.name}</span>
        <span className="caption block truncate text-muted-foreground">{address(place!)}</span>
      </span>
      <span className="flex max-w-1/2 flex-wrap items-center justify-end gap-x-3 gap-y-1">
        {!!holders?.length && (
          <span className="flex flex-wrap justify-end gap-1">
            {holders.map((a) => (
              <span key={a.id}>
                <Seal name={a.name} hue={a.hue} size={24} />
                <span className="sr-only">{a.name}</span>
              </span>
            ))}
          </span>
        )}
        <Word of={standing(useSteady(space))} />
      </span>
      <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
    </Link>
  )
}

function Add({ close }: { close(): void }) {
  const navigate = useNavigate()
  const add = useAct(async (place: Place) => {
    const { spaceId } = await api.createSpace({ place })
    // That page would not know it yet.
    await refresh()
    await navigate({ to: "/admin/spaces/$spaceId", params: { spaceId } })
  })
  return (
    <PlaceForm change={add} yes={m.provider_connect()} no={m.provider_not_now()} close={close} />
  )
}
