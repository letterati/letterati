import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useNavigate } from "@tanstack/react-router"
import { cn } from "cn"

import { tokens } from "@/lib/agent-contexts"
import { cameToNothing, cost, outcome, type Purpose, purposeName, useJobs } from "@/lib/agent-jobs"
import { providerName, useModels } from "@/lib/models"
import { plain } from "@/lib/plain"
import { when } from "@/lib/when"
import { OneOf } from "@/one-of"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import { type Job, Job_State as State, type JobTotal } from "@rpc/letterati/v1/jobs_pb"
import { Button } from "@/ui/button"

/** Stands for no purpose in particular; none is called that. */
const all = "all"

/** What models did for an agent beside its own steps: what that comes to, and each call by
 * itself. */
export function AgentJobs({ agent, purpose }: { agent: Agent; purpose?: Purpose }) {
  const { data, error, hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage } =
    useJobs(agent.id, purpose)
  const navigate = useNavigate()
  // The providers' names are read by those who write them.
  useModels()
  if (!data) return error && <p className="ui text-stuck">{m.read_failed()}</p>
  const { purposes = [], totals = [], totalDays = 0 } = data.pages[0] ?? {}
  const jobs = data.pages.flatMap((p) => p.jobs)
  const offered = [...new Set([...purposes, ...(purpose ? [purpose] : [])])]
  if (offered.length === 0) return <p className="ui text-muted-foreground">{m.jobs_none()}</p>
  return (
    <>
      {totals.length > 0 && (
        <Part title={m.jobs_total({ days: totalDays })}>
          <Totals of={totals} />
          <p className="remark text-pretty text-muted-foreground">{m.jobs_total_note()}</p>
        </Part>
      )}
      <Part title={m.jobs_calls()}>
        <div className="-mx-2 flex">
          <OneOf
            label={m.jobs_purpose()}
            value={purpose ?? all}
            choices={[
              [all, m.jobs_all()],
              ...offered.map((o): [string, string] => [o, purposeName(o)]),
            ]}
            choose={(to) =>
              void navigate({
                to: "/admin/agents/$agentId/jobs",
                params: { agentId: agent.id },
                search: to === all ? {} : { purpose: to as Purpose },
                replace: true,
              })
            }
          />
        </div>
        {jobs.length > 0 ? (
          <Calls of={jobs} />
        ) : (
          <p className="ui text-muted-foreground">{m.jobs_none_for()}</p>
        )}
        {isFetchNextPageError && <p className="ui text-stuck">{m.models_failed()}</p>}
        {hasNextPage && (
          <Button
            variant="outline"
            className="justify-self-start max-md:h-11"
            disabled={isFetchingNextPage}
            onClick={() => void fetchNextPage()}
          >
            {m.jobs_more()}
          </Button>
        )}
      </Part>
    </>
  )
}

/** The columns take what their words need, and the model has the rest of the width. No word of
 * Chinese is broken, so that a date and a reason stay whole. */
const table = "ui w-full border-collapse break-keep tabular-nums"
const cell = "px-1.5 py-2 align-baseline"
const head = cn(cell, "font-normal")
const right = cn(cell, "text-right whitespace-nowrap")

/** What has a column of its own only where there is room for all of them. */
const wide = "max-lg:hidden"
const narrow = "lg:hidden"

const Model = ({ of: { provider, model } }: { of: Job | JobTotal }) => (
  <>
    {plain(model)}
    <span className="text-muted-foreground">
      {"\u00a0· "}
      <span className="inline-block">{providerName(provider)}</span>
    </span>
  </>
)

function Totals({ of }: { of: JobTotal[] }) {
  return (
    <Card>
      <table className={table}>
        <thead className="label text-left text-muted-foreground">
          <tr>
            <th className={cn(head, "pl-4.5 max-lg:w-full lg:min-w-21")}>{m.jobs_purpose()}</th>
            <th className={cn(head, wide, "w-full")}>{m.jobs_model()}</th>
            <th className={cn(right, "min-w-14 font-normal")}>{m.jobs_count()}</th>
            <th className={cn(right, wide, "min-w-14 font-normal")}>{m.jobs_failed()}</th>
            <th className={cn(right, wide, "min-w-16 font-normal")}>{m.contexts_step_input()}</th>
            <th className={cn(right, wide, "min-w-16 font-normal")}>{m.contexts_step_output()}</th>
            <th className={cn(right, "min-w-24 pr-4.5 font-normal lg:min-w-33")}>
              {m.jobs_cost()}
            </th>
          </tr>
        </thead>
        <tbody>
          {of.map((t) => {
            const lacking = t.unpriced > 0 && m.jobs_unpriced({ count: t.unpriced })
            return (
              <tr key={`${t.purpose} ${t.provider} ${t.model}`} className="border-t">
                <td className={cn(cell, "pl-4.5 lg:whitespace-nowrap")}>
                  {purposeName(t.purpose)}
                  <span className={cn("label block wrap-anywhere", narrow)}>
                    <Model of={t} />
                  </span>
                </td>
                <td className={cn(cell, wide, "wrap-anywhere")}>
                  <Model of={t} />
                </td>
                <td className={right}>
                  {t.jobs}
                  {t.failed > 0 && (
                    <span className={cn("label block text-fault", narrow)}>
                      {m.jobs_failed_count({ count: t.failed })}
                    </span>
                  )}
                </td>
                <td className={cn(right, wide)}>{t.failed}</td>
                <td className={cn(right, wide)}>{tokens(t.inputTokens)}</td>
                <td className={cn(right, wide)}>{tokens(t.outputTokens)}</td>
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
    </Card>
  )
}

function Calls({ of }: { of: Job[] }) {
  return (
    <Card>
      <table className={table}>
        <thead className="label text-left text-muted-foreground">
          <tr>
            <th className={cn(head, wide, "min-w-34 pl-4.5")}>{m.jobs_when()}</th>
            <th className={cn(head, "max-lg:w-full max-lg:pl-4.5")}>{m.jobs_purpose()}</th>
            <th className={cn(head, wide, "w-full")}>{m.jobs_model()}</th>
            <th className={cn(head, wide, "text-right")}>{m.contexts_step_input()}</th>
            <th className={cn(head, wide, "text-right")}>{m.contexts_step_read()}</th>
            <th className={cn(head, wide, "text-right")}>{m.contexts_step_output()}</th>
            <th className={cn(head, wide, "text-right")}>{m.jobs_took()}</th>
            <th className={cn(head, wide)}>{m.jobs_result()}</th>
            <th className={cn(head, "pr-4.5 text-right")}>{m.jobs_cost()}</th>
          </tr>
        </thead>
        <tbody>
          {of.map((j) => (
            <Row key={j.id} of={j} />
          ))}
        </tbody>
      </table>
    </Card>
  )
}

function Row({ of }: { of: Job }) {
  const { began, purpose, model, state, tookMs, inputTokens, cachedTokens, outputTokens } = of
  const at = began ? when(timestampMs(began), "short") : ""
  const tone = cameToNothing(of) ? "text-fault" : state === State.GOING_ON && "text-working"
  return (
    <tr className="border-t">
      <td className={cn(cell, wide, "label pl-4.5 text-muted-foreground")}>{at}</td>
      <td className={cn(cell, "max-lg:pl-4.5 lg:whitespace-nowrap")}>
        {purposeName(purpose)}
        <span className={cn("label block wrap-anywhere text-muted-foreground", narrow)}>
          {at} · <span className="inline-block">{plain(model)}</span>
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
