import { timestampMs } from "@bufbuild/protobuf/wkt"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Favorite } from "@rpc/letterati/v1/favorites_pb"

import { Excerpt } from "@/conversation"
import { Keep } from "@/keep"
import { useAgents } from "@/lib/agents"
import { personOf } from "@/lib/coding"
import { keep, useFavoriteCount, useFavorites, useSteps } from "@/lib/favorites"
import type { Person } from "@/lib/mention"
import { when } from "@/lib/when"
import { Card, Onward, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { MessageLink, placeName } from "@/place"
import { Steps } from "@/timeline"
import { Button } from "@/ui/button"

/** The way to what the user keeps of an agent. */
export function FavoritesPart({ agent: { id: agentId } }: { agent: Agent }) {
  const count = useFavoriteCount(agentId)
  if (count === undefined) return null
  return (
    <Part title={m.favorites_title()}>
      <Card>
        <Onward
          to="/agents/$agentId/favorites"
          label={count > 0 ? m.favorites_count({ count }) : m.agent_none()}
        />
      </Card>
    </Part>
  )
}

/** All that the user keeps of an agent, to be read again. */
export function Favorites({ agent }: { agent: Agent }) {
  const { data, error, refetch, fetchNextPage, hasNextPage, isFetchingNextPage } = useFavorites(
    agent.id,
  )
  if (!data) return error && <ReadFailed again={refetch} />
  const all = data.pages.flatMap((page) => page.favorites)
  if (all.length === 0) return <p className="ui text-muted-foreground">{m.favorites_none()}</p>
  return (
    <>
      {all.map((one) => (
        <Exchange key={one.id} agent={agent} of={one} />
      ))}
      {error && <p className="ui text-stuck">{m.models_failed()}</p>}
      {hasNextPage && (
        <Button
          variant="outline"
          className="justify-self-start max-md:h-11"
          disabled={isFetchingNextPage}
          onClick={() => void fetchNextPage()}
        >
          {m.favorites_more()}
        </Button>
      )}
    </>
  )
}

function Exchange({
  agent,
  of: { id, conversationId, place, at, events, others },
}: {
  agent: Agent
  of: Favorite
}) {
  const agents = useAgents()
  const [kept, setKept] = useState(true)
  const [failed, setFailed] = useState(false)
  const said = events.filter((e) => e.body.case === "message" || e.body.case === "letter")
  // Any message of the agent's leads to the exchange.
  const own = said.find((e) => e.agentId === agent.id)
  const title = `${when(at ? timestampMs(at) : 0)} · ${place ? placeName(place) : m.space_log_alone({ name: agent.name })}`

  async function set(on: boolean) {
    setKept(on)
    setFailed(false)
    try {
      await keep(conversationId, own!.id, on)
    } catch {
      setKept(!on)
      setFailed(true)
    }
  }
  function who(by: string): Person {
    const known = agents?.find((a) => a.id === by)
    if (known) return known
    const other = others.find((o) => o.id === by)
    if (other?.vendor) return personOf(other)
    return { id: by, name: other?.name ?? "", external: true }
  }
  return (
    <section
      aria-label={title}
      className="grid grid-cols-[minmax(0,1fr)] gap-5 border-t pt-6 first:border-t-0 first:pt-0"
    >
      <header className="flex items-start justify-between gap-3">
        <h2 className="label min-w-0 pt-0.5 wrap-anywhere">
          <MessageLink
            agentId={agent.id}
            id={conversationId}
            of={place}
            event={(said[0] ?? events[0])!.id}
            className="text-muted-foreground underline decoration-border underline-offset-3 hover:decoration-current max-md:-my-3 max-md:inline-block max-md:py-3"
          >
            {title}
          </MessageLink>
        </h2>
        <Keep kept={kept} set={(on) => void set(on)} />
      </header>
      {failed && (
        <p role="alert" className="ui text-stuck">
          {m.models_failed()}
        </p>
      )}
      <div className={cn(!kept && "opacity-50")}>
        <Excerpt events={events} who={who} place={place} agent={agent.name} />
      </div>
      {kept && <Process agent={agent} id={id} />}
    </section>
  )
}

/** How it came to what it said: read once one wants to see it. */
function Process({ agent, id }: { agent: Agent; id: bigint }) {
  const [shown, setShown] = useState(false)
  const { data, error, refetch } = useSteps(agent.id, id, shown)
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <Button
        variant="ghost"
        size="sm"
        aria-expanded={shown}
        className="-ml-2 justify-self-start text-muted-foreground max-md:h-11"
        onClick={() => setShown(!shown)}
      >
        <ChevronRight className={cn(shown && "rotate-90")} />
        {m.favorite_steps()}
      </Button>
      {shown && error && <ReadFailed again={refetch} />}
      {shown && data && <Steps agent={agent} wakes={data} />}
    </div>
  )
}
