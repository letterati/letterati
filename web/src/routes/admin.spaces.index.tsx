import { Seal } from "@letterati/react"
import { createFileRoute, Link, useLocation, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { useState } from "react"

import { Command } from "@/command"
import { useAgents } from "@/lib/agents"
import { address } from "@/lib/place"
import { AddKibotos, KibotosPart, type NewMachine } from "@/kibotos"
import { portraitOf } from "@/lib/portrait"
import { api, refresh, standing, useAct, useSpaces, useSteady } from "@/lib/spaces"
import { Actions } from "@/models"
import { Card, lineOf, pressable, Page } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import type { Space } from "@rpc/letterati/v1/spaces_pb"
import { type Place, PlaceForm } from "@/space-place"
import { forget, Word } from "@/space-state"
import { Button } from "@/ui/button"

export const Route = createFileRoute("/admin/spaces/")({
  component: Spaces,
  // Whether the page is opened to change the key of Kibotos Cloud.
  validateSearch: ({ change }: Record<string, unknown>): { change?: "kibotos" } =>
    change === "kibotos" ? { change } : {},
})

function Spaces() {
  const { data, error, refetch } = useSpaces()
  const { change } = Route.useSearch()
  const navigate = Route.useNavigate()
  const left = useLocation({ select: (l) => l.state.left })
  const leftContainer = useLocation({ select: (l) => l.state.leftContainer })
  const [adding, setAdding] = useState<"machine" | "container" | "kibotos">()
  const close = () => setAdding(undefined)
  return (
    <Page title={m.spaces_title()} back="/admin">
      <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
        {left && (
          <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
            <p className="ui text-pretty text-caution">
              {(leftContainer ? m.spaces_left_container : m.spaces_left)({ name: left })}
            </p>
            {!leftContainer && <Command>{forget}</Command>}
          </div>
        )}
        {error && !data && <ReadFailed again={refetch} />}
        {!!data?.spaces.length && (
          <Card>
            {data.spaces.map((space) => (
              <Row key={space.id} space={space} />
            ))}
          </Card>
        )}
        {data?.spaces.length === 0 && (
          <p className="ui text-pretty text-muted-foreground">
            {data.containers ? m.spaces_none_container() : m.spaces_none()}
          </p>
        )}
        {data &&
          (adding ? (
            <Card>
              <div className="px-4.5 py-3.5">
                {adding === "container" ? (
                  <AddContainer close={close} />
                ) : adding === "kibotos" ? (
                  <AddInCloud close={close} />
                ) : (
                  <Add close={close} />
                )}
              </div>
            </Card>
          ) : (
            <Actions>
              {data.containers && (
                <Button className="max-md:h-11" onClick={() => setAdding("container")}>
                  {m.spaces_new()}
                </Button>
              )}
              {data.kibotos && (
                <Button
                  variant={data.containers ? "outline" : "default"}
                  className="max-md:h-11"
                  onClick={() => setAdding("kibotos")}
                >
                  {m.spaces_new_kibotos()}
                </Button>
              )}
              <Button
                variant={data.containers || data.kibotos ? "outline" : "default"}
                className="max-md:h-11"
                onClick={() => setAdding("machine")}
              >
                {m.spaces_add()}
              </Button>
            </Actions>
          ))}
        {data && (
          <KibotosPart
            spaces={data}
            wanted={!!change}
            // Loaded again, the page would open the form once more.
            changed={() => void navigate({ search: {}, replace: true })}
          />
        )}
      </div>
    </Page>
  )
}

function Row({ space }: { space: Space }) {
  const agents = useAgents()
  const { id, place, grants, container, kibotos } = space
  const holders = agents?.filter((a) => grants.some((g) => g.agentId === a.id))
  return (
    <Link
      to="/admin/spaces/$spaceId"
      params={{ spaceId: id }}
      className={cn(lineOf, pressable, "flex-nowrap")}
    >
      <span className="min-w-0 flex-1">
        <span className="block truncate">{place!.name}</span>
        <span className="caption block truncate text-muted-foreground">
          {container ? m.space_container() : kibotos ? m.kibotos() : address(place!)}
        </span>
      </span>
      <span className="flex max-w-1/2 flex-wrap items-center justify-end gap-x-3 gap-y-1">
        {!!holders?.length && (
          <span className="flex flex-wrap justify-end gap-1">
            {holders.map((a) => (
              <span key={a.id}>
                <Seal {...portraitOf(a)} size={24} />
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

/** Adds one and goes to its page. */
function useAdd<T = Place>(make: (place: T) => Promise<{ spaceId: string }>) {
  const navigate = useNavigate()
  return useAct(async (place: T) => {
    const { spaceId } = await make(place)
    // That page would not know it yet.
    await refresh()
    await navigate({ to: "/admin/spaces/$spaceId", params: { spaceId } })
  })
}

function AddContainer({ close }: { close(): void }) {
  const add = useAdd(({ name }) => api.createContainer({ name }))
  return (
    <PlaceForm
      named
      change={add}
      yes={m.space_container_new()}
      no={m.space_container_not_now()}
      close={close}
    >
      <p className="ui text-pretty text-muted-foreground">{m.space_container_new_text()}</p>
    </PlaceForm>
  )
}

function AddInCloud({ close }: { close(): void }) {
  const add = useAdd((machine: NewMachine) => api.createKibotosSpace(machine))
  return <AddKibotos change={add} close={close} />
}

function Add({ close }: { close(): void }) {
  const add = useAdd((place) => api.createSpace({ place }))
  return (
    <PlaceForm change={add} yes={m.provider_connect()} no={m.provider_not_now()} close={close} />
  )
}
