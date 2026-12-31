import { timestampMs } from "@bufbuild/protobuf/wkt"
import { cn } from "cn"
import type { ReactNode } from "react"

import { Column, Tabled } from "@/columns"
import { tokens } from "@/lib/agent-contexts"
import { useAgents } from "@/lib/agents"
import {
  cameToNothing,
  cost,
  outcome,
  type Purpose,
  purposeName,
  useCalls,
} from "@/lib/model-calls"
import { providerName, useModels } from "@/lib/models"
import { plain } from "@/lib/plain"
import { when } from "@/lib/when"
import { OneOf } from "@/one-of"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { type Call, Call_State as State, type CallTotal } from "@rpc/letterati/v1/calls_pb"
import { Button } from "@/ui/button"

/** Stands for no purpose or agent in particular; none is called that. */
const all = "all"

/** What models did beside an agent's own steps, or for everybody and nobody where none is
 * chosen: what that comes to, and each call by itself. */
export function ModelCalls({
  agentId,
  purpose,
  choose,
  whose,
}: {
  agentId?: string
  purpose?: Purpose
  choose(purpose?: Purpose): void
  /** Chooses the agent, where there is something to choose. */
  whose?: ReactNode
}) {
  const {
    data,
    error,
    refetch,
    hasNextPage,
    isFetchingNextPage,
    isFetchNextPageError,
    fetchNextPage,
  } = useCalls(agentId, purpose)
  // The providers' names are read by those who write them.
  useModels()
  if (!data)
    return (
      error && (
        <div className="lg:p-4.5">
          <ReadFailed again={refetch} />
        </div>
      )
    )
  const { purposes = [], totals = [], totalDays = 0 } = data.pages[0] ?? {}
  const calls = data.pages.flatMap((p) => p.calls)
  const offered = [...new Set([...purposes, ...(purpose ? [purpose] : [])])]
  const nothing = "ui text-muted-foreground lg:px-4.5 lg:py-3"
  return (
    <Tabled>
      <Column
        place="table"
        label={m.calls_calls()}
        head={
          (whose || offered.length > 0) && (
            <div className="flex min-h-13 items-center gap-1 max-lg:-mx-2 lg:px-2.5">
              {whose}
              {offered.length > 0 && (
                <OneOf
                  label={m.calls_purpose()}
                  value={purpose ?? all}
                  choices={[
                    [all, m.calls_all()],
                    ...offered.map((o): [string, string] => [o, purposeName(o)]),
                  ]}
                  choose={(to) => choose(to === all ? undefined : (to as Purpose))}
                />
              )}
            </div>
          )
        }
      >
        {calls.length > 0 ? (
          <Calls of={calls} named={!agentId} />
        ) : (
          <p className={nothing}>{offered.length > 0 ? m.calls_none_for() : m.calls_none()}</p>
        )}
        {(isFetchNextPageError || hasNextPage) && (
          <div className="grid gap-3 max-lg:pt-3 lg:p-4.5">
            {isFetchNextPageError && <p className="ui text-stuck">{m.models_failed()}</p>}
            {hasNextPage && (
              <Button
                variant="outline"
                className="justify-self-start max-md:h-11"
                disabled={isFetchingNextPage}
                onClick={() => void fetchNextPage()}
              >
                {m.calls_more()}
              </Button>
            )}
          </div>
        )}
      </Column>
      {offered.length > 0 && (
        <Column
          place="sum"
          label={m.calls_total({ days: totalDays })}
          head={
            <h2 className="ui-strong flex min-h-13 items-center lg:px-4.5">
              {m.calls_total({ days: totalDays })}
            </h2>
          }
        >
          {totals.length > 0 ? (
            <Totals of={totals} />
          ) : (
            <p className={nothing}>{m.calls_none_for()}</p>
          )}
          <p className="remark pt-3 text-pretty text-muted-foreground lg:px-4.5 lg:pb-3">
            {m.calls_total_note()}
          </p>
        </Column>
      )}
    </Tabled>
  )
}

/** The columns take what their words need, and the model has the rest of the width. No word of
 * Chinese is broken, so that a date and a reason stay whole. */
const table = "ui w-full border-collapse break-keep tabular-nums"
const cell = "px-1.5 py-2 align-baseline"
const head = cn(cell, "font-normal")
const right = cn(cell, "text-right whitespace-nowrap")

/** What has a column of its own only where there is room for all of them. */
const wide = "@max-[42rem]:hidden"
const narrow = "@min-[42rem]:hidden"
/** What comes to a sum has a column still beside the calls, where there is some room. */
const middling = "@max-[26rem]:hidden"

const Model = ({ of: { provider, model } }: { of: Call | CallTotal }) => (
  <>
    {plain(model)}
    <span className="text-muted-foreground">
      {"\u00a0· "}
      <span className="inline-block">{providerName(provider)}</span>
    </span>
  </>
)

function Totals({ of }: { of: CallTotal[] }) {
  return (
    <div className="@container max-lg:border max-lg:bg-card lg:border-b">
      <table className={table}>
        <thead className="label text-left text-muted-foreground">
          <tr>
            <th className={cn(head, "pl-4.5 @max-[42rem]:w-full @min-[42rem]:min-w-21")}>
              {m.calls_purpose()}
            </th>
            <th className={cn(head, wide, "w-full")}>{m.calls_model()}</th>
            <th className={cn(right, "min-w-14 font-normal")}>{m.calls_count()}</th>
            <th className={cn(right, wide, "min-w-14 font-normal")}>{m.calls_failed()}</th>
            <th className={cn(right, middling, "font-normal @min-[42rem]:min-w-16")}>
              {m.contexts_step_input()}
            </th>
            <th className={cn(right, middling, "font-normal @min-[42rem]:min-w-16")}>
              {m.contexts_step_output()}
            </th>
            <th className={cn(right, "min-w-24 pr-4.5 font-normal @min-[42rem]:min-w-33")}>
              {m.calls_cost()}
            </th>
          </tr>
        </thead>
        <tbody>
          {of.map((t) => {
            const lacking = t.unpriced > 0 && m.calls_unpriced({ count: t.unpriced })
            return (
              <tr key={`${t.purpose} ${t.provider} ${t.model}`} className="border-t">
                <td className={cn(cell, "pl-4.5 @min-[42rem]:whitespace-nowrap")}>
                  {purposeName(t.purpose)}
                  <span className={cn("label block wrap-anywhere", narrow)}>
                    <Model of={t} />
                  </span>
                </td>
                <td className={cn(cell, wide, "wrap-anywhere")}>
                  <Model of={t} />
                </td>
                <td className={right}>
                  {t.calls}
                  {t.failed > 0 && (
                    <span className={cn("label block text-fault", narrow)}>
                      {m.calls_failed_count({ count: t.failed })}
                    </span>
                  )}
                </td>
                <td className={cn(right, wide)}>{t.failed}</td>
                <td className={cn(right, middling)}>{tokens(t.inputTokens)}</td>
                <td className={cn(right, middling)}>{tokens(t.outputTokens)}</td>
                <td className={cn(right, "pr-4.5")}>
                  {lacking && (
                    <span className={cn("label text-muted-foreground", wide)}>{lacking} · </span>
                  )}
                  {cost(t.cost)}
                  {lacking && (
                    <span className={cn("label block text-muted-foreground", narrow)}>
                      {lacking}
                    </span>
                  )}
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

/** Whose each is stands there where that is not the same for all. */
function Calls({ of, named }: { of: Call[]; named: boolean }) {
  const agents = useAgents()
  const whose = ({ agentId }: Call) => agents?.find((a) => a.id === agentId)?.name
  return (
    <div className="@container max-lg:border max-lg:bg-card lg:border-b">
      <table className={table}>
        <thead className="label text-left text-muted-foreground">
          <tr>
            <th className={cn(head, wide, "min-w-34 pl-4.5")}>{m.calls_when()}</th>
            <th className={cn(head, "@max-[42rem]:w-full @max-[42rem]:pl-4.5")}>
              {m.calls_purpose()}
            </th>
            <th className={cn(head, wide, "w-full")}>{m.calls_model()}</th>
            <th className={cn(head, wide, "text-right")}>{m.contexts_step_input()}</th>
            <th className={cn(head, wide, "text-right")}>{m.contexts_step_read()}</th>
            <th className={cn(head, wide, "text-right")}>{m.contexts_step_output()}</th>
            <th className={cn(head, wide, "text-right")}>{m.calls_took()}</th>
            <th className={cn(head, wide)}>{m.calls_result()}</th>
            <th className={cn(head, "pr-4.5 text-right")}>{m.calls_cost()}</th>
          </tr>
        </thead>
        <tbody>
          {of.map((c) => (
            <Row key={c.id} of={c} whose={named ? whose(c) : undefined} />
          ))}
        </tbody>
      </table>
    </div>
  )
}

function Row({ of, whose }: { of: Call; whose?: string }) {
  const { began, purpose, model, state, tookMs, inputTokens, cachedTokens, outputTokens } = of
  const at = began ? when(timestampMs(began), "short") : ""
  const tone = cameToNothing(of) ? "text-fault" : state === State.GOING_ON && "text-working"
  return (
    <tr className="border-t">
      <td
        className={cn(
          cell,
          wide,
          "label pl-4.5 text-muted-foreground @min-[56rem]:whitespace-nowrap",
        )}
      >
        {at}
      </td>
      <td className={cn(cell, "@max-[42rem]:pl-4.5 @min-[42rem]:whitespace-nowrap")}>
        {purposeName(purpose)}
        {whose && (
          <span className={cn("label block max-w-32 truncate text-muted-foreground", wide)}>
            {whose}
          </span>
        )}
        <span className={cn("label block wrap-anywhere text-muted-foreground", narrow)}>
          {at} · {whose && <>{whose} · </>}
          <span className="inline-block">{plain(model)}</span>
        </span>
      </td>
      <td className={cn(cell, wide, "wrap-anywhere")}>
        <Model of={of} />
      </td>
      <td className={cn(right, wide)}>{tokens(inputTokens)}</td>
      <td className={cn(right, wide)}>{tokens(cachedTokens)}</td>
      <td className={cn(right, wide)}>{tokens(outputTokens)}</td>
      <td className={cn(right, wide, "text-muted-foreground")}>
        {tookMs === undefined
          ? "—"
          : m.timeline_seconds({ seconds: (Number(tookMs) / 1000).toFixed(1) })}
      </td>
      <td className={cn(cell, wide, tone)}>{outcome(of)}</td>
      <td className={cn(right, "pr-4.5")}>
        {cost(of.cost)}
        {tone && <span className={cn("label block", narrow, tone)}>{outcome(of)}</span>}
      </td>
    </tr>
  )
}
