import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createFileRoute, Link } from "@tanstack/react-router"
import { cn } from "cn"

import { useAgents } from "@/lib/agents"
import { useArchived } from "@/lib/rooms"
import { when } from "@/lib/when"
import { Why } from "@/models"
import { Card, lineOf, pressable, Page } from "@/page"
import { m } from "@/paraglide/messages"
import { Faces } from "@/room"

export const Route = createFileRoute("/rooms/archived")({ component: Archived })

function Archived() {
  const agents = useAgents()
  const { data, error } = useArchived()
  return (
    <Page title={m.room_archived()} back="/">
      {error && !data && <Why reason={{ text: m.models_failed() }} />}
      {data?.length === 0 && <p className="ui text-muted-foreground">{m.room_archived_none()}</p>}
      {!!data?.length && (
        <Card>
          {data.map(({ id, topic, members, lastMessageAt }) => (
            <Link
              key={id}
              to="/rooms/$roomId"
              params={{ roomId: id }}
              className={cn(lineOf, pressable, "flex-nowrap")}
            >
              <span className="flex min-w-0 items-center gap-2.5">
                <Faces of={(agents ?? []).filter((a) => members.some((p) => p.agentId === a.id))} />
                <span className="truncate">{topic}</span>
              </span>
              {lastMessageAt && (
                <span className="label shrink-0 text-muted-foreground">
                  {when(timestampMs(lastMessageAt))}
                </span>
              )}
            </Link>
          ))}
        </Card>
      )}
    </Page>
  )
}
