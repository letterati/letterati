import { type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt"
import { Link, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"

import { endName, percent, tokens, useContexts } from "@/lib/agent-contexts"
import { timeOf, when } from "@/lib/when"
import { OneOf } from "@/one-of"
import { Card } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { placeName } from "@/place"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { ContextSummary } from "@rpc/letterati/v1/contexts_pb"
import { Button } from "@/ui/button"

/** Stands for no conversation in particular; no id is like it. */
const all = "all"

/** All contexts an agent ever had, to find the one in which something went wrong. */
export function AgentContexts({ agent, conversation }: { agent: Agent; conversation?: string }) {
  const {
    data,
    error,
    refetch,
    hasNextPage,
    isFetchingNextPage,
    isFetchNextPageError,
    fetchNextPage,
  } = useContexts(agent.id, conversation)
  const navigate = useNavigate()
  const contexts = data?.pages.flatMap((p) => p.contexts) ?? []
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
      <div className="-mx-2 flex">
        <OneOf
          label={m.timeline_where()}
          value={conversation ?? all}
          choices={[
            [all, m.timeline_everywhere()],
            [agent.mainConversationId, m.space_log_alone({ name: agent.name })],
            ...(data?.pages[0]?.rooms ?? []).map((r): [string, string] => [r.id, placeName(r)]),
          ]}
          choose={(to) =>
            void navigate({
              to: "/admin/agents/$agentId/contexts",
              params: { agentId: agent.id },
              search: to === all ? {} : { conversation: to },
              replace: true,
            })
          }
        />
      </div>
      {error && !data && <ReadFailed again={refetch} />}
      {data && contexts.length === 0 && (
        <p className="ui text-muted-foreground">
          {conversation ? m.contexts_none_here() : m.contexts_none()}
        </p>
      )}
      {contexts.length > 0 && (
        <Card>
          <table className="ui w-full table-fixed border-collapse">
            <thead className="label text-left text-muted-foreground">
              <tr>
                <th className={cn(cell, "w-27 pl-4.5 font-normal max-md:w-auto")}>
                  {m.contexts_number()}
                </th>
                <th className={cn(cell, wide, "font-normal")}>{m.contexts_conversation()}</th>
                <th className={cn(cell, wide, "w-37 font-normal")}>{m.contexts_when()}</th>
                <th className={cn(cell, wide, "w-13 text-right font-normal")}>
                  {m.contexts_steps()}
                </th>
                <th className={cn(cell, "w-29 text-right font-normal max-md:w-24")}>
                  {m.contexts_input_of_most()}
                </th>
                <th className={cn(cell, "w-17 text-right font-normal max-md:w-18 max-md:pr-4.5")}>
                  {m.contexts_hit_rate()}
                </th>
                <th className={cn(cell, wide, "w-31 pr-4.5 font-normal")}>{m.contexts_ended()}</th>
              </tr>
            </thead>
            <tbody>
              {contexts.map((one) => (
                <Row key={one.id} agent={agent} of={one} conversation={conversation} />
              ))}
            </tbody>
          </table>
        </Card>
      )}
      {isFetchNextPageError && <p className="ui text-stuck">{m.models_failed()}</p>}
      {hasNextPage && (
        <Button
          variant="outline"
          className="justify-self-start max-md:h-11"
          disabled={isFetchingNextPage}
          onClick={() => void fetchNextPage()}
        >
          {m.contexts_more()}
        </Button>
      )}
    </div>
  )
}

export const cell = "px-2 py-2 align-baseline"

/** What a phone has no room for in a column of its own. */
export const wide = "max-md:hidden"

function Row({
  agent,
  of,
  conversation,
}: {
  agent: Agent
  of: ContextSummary
  conversation?: string
}) {
  const { id, number, room, closed, ended, steps, inputTokens, mostTokens, cached } = of
  const name = room ? placeName(room) : m.space_log_alone({ name: agent.name })
  const share =
    inputTokens !== undefined && mostTokens > 0n
      ? percent(Number(inputTokens) / Number(mostTokens))
      : undefined
  return (
    <tr className="relative border-t tabular-nums hover:bg-muted">
      <td className={cn(cell, "pl-4.5")}>
        <div className="flex min-w-0 items-baseline gap-2">
          <Link
            to="/admin/agents/$agentId/contexts/$contextId"
            params={{ agentId: agent.id, contextId: id }}
            search={conversation ? { conversation } : {}}
            className="outline-none after:absolute after:inset-0 focus-visible:after:ring-2 focus-visible:after:ring-ring focus-visible:after:ring-inset"
          >
            #{number}
          </Link>
          <span className="truncate md:hidden">{name}</span>
          {!closed && <span className="label shrink-0 text-done">{m.contexts_in_use()}</span>}
        </div>
        <span className="label block text-muted-foreground md:hidden">
          <span className="break-keep">{period(of)}</span>
          {closed && ` · ${endName(ended)}`}
        </span>
      </td>
      <td className={cn(cell, wide)}>
        <span className="line-clamp-2 wrap-anywhere">{name}</span>
      </td>
      <td className={cn(cell, wide, "label break-keep text-muted-foreground")}>{period(of)}</td>
      <td className={cn(cell, wide, "text-right")}>{steps}</td>
      <td className={cn(cell, "text-right")}>
        {tokens(inputTokens)}
        {share && (
          <>
            <span className="text-muted-foreground max-md:hidden"> · </span>
            <span className="max-md:label max-md:block max-md:text-muted-foreground">{share}</span>
          </>
        )}
      </td>
      <td className={cn(cell, "text-right max-md:pr-4.5")}>
        {cached === undefined ? "—" : percent(cached)}
      </td>
      <td className={cn(cell, wide, "label pr-4.5 text-muted-foreground")}>
        {closed ? endName(ended) : "—"}
      </td>
    </tr>
  )
}

const ms = (at?: Timestamp) => (at ? timestampMs(at) : 0)

/** When a context was in use. Where it ended on the day it began, that is said once. Its
 * lines break between the two times, and never within one. */
function period({ began, closed }: ContextSummary) {
  const [from, to] = [ms(began), ms(closed)]
  if (!closed) return whole(m.contexts_since({ time: when(from, "short") }))
  const same = new Date(from).toDateString() === new Date(to).toDateString()
  return m.contexts_from_to({
    from: whole(when(from, "short")),
    to: `\u200b${whole(same ? timeOf(to) : when(to, "short"))}`,
  })
}

const whole = (time: string) => time.replaceAll(/\s/g, "\u00a0")
