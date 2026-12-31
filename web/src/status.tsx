import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Seal } from "@letterati/react"
import { Link, type LinkProps } from "@tanstack/react-router"
import { cn } from "cn"
import { type ReactNode, useId } from "react"

import { Fold } from "@/fold"
import { useAgents } from "@/lib/agents"
import { useCore } from "@/lib/core"
import { called, platformName } from "@/lib/im"
import { briefly, providerName, purpose, type Target, type Use, useModels } from "@/lib/models"
import { plain } from "@/lib/plain"
import { portraitOf } from "@/lib/portrait"
import { skillsProblem } from "@/lib/skill"
import { standing } from "@/lib/spaces"
import { useStatus } from "@/lib/status"
import { when } from "@/lib/when"
import { mending } from "@/mending"
import { larkTroubles } from "@/messaging-lark"
import { State } from "@/messaging-parts"
import { telegramTroubles } from "@/messaging-telegram"
import { Card, lineOf, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { Word } from "@/space-state"
import { buttonVariants } from "@/ui/button"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import { type GetModelsResponse, ModelProblem_Kind } from "@rpc/letterati/v1/models_pb"
import type { Check, ModelInUse } from "@rpc/letterati/v1/status_pb"

/** What is to be done, each with the way there, what is in order in one line, and which
 * model each agent talks with. */
export function Status() {
  const { data, error, refetch } = useStatus()
  // The names of compatible providers are known from there.
  const { data: models } = useModels()
  const agents = useAgents()
  if (!data || !models || !agents) return error && !data && <ReadFailed again={refetch} />
  const open = data.checks.filter((c) => !c.ok)
  const fine = data.checks.filter((c) => c.ok)
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-8">
      <Card label={m.status_checks()}>
        {open.map((check) => (
          <Open key={keyOf(check)} {...words(check, agents, models)} />
        ))}
        {fine.length > 0 && (
          <Fold label={(open.length > 0 ? m.status_rest : m.status_all)({ count: fine.length })}>
            <dl className="grid gap-x-6 gap-y-2 py-3 pr-4.5 pl-10.5 sm:grid-cols-[minmax(0,14rem)_minmax(0,1fr)] max-sm:gap-y-0">
              {fine.map((check) => {
                const { title, state } = words(check, agents, models)
                return (
                  <div key={keyOf(check)} className="contents">
                    <dt className="ui wrap-anywhere">{title}</dt>
                    <dd className="ui wrap-anywhere text-muted-foreground max-sm:pb-2">{state}</dd>
                  </div>
                )
              })}
            </dl>
          </Fold>
        )}
      </Card>
      {data.models.length > 0 && (
        <Part title={m.status_running()}>
          <Card>
            {data.models.map((of) => (
              <Running key={of.agentId} of={of} agent={agents.find((a) => a.id === of.agentId)} />
            ))}
          </Card>
        </Part>
      )}
      <About />
    </div>
  )
}

function About() {
  const core = useCore()
  if (core.state !== "connected") return null
  const said = [
    [m.core_version(), core.version],
    [m.core_migration(), core.migration],
    [m.core_since(), when(core.startedAt)],
  ] as const
  return (
    <Part title={m.core_title()}>
      <dl className="remark flex flex-wrap gap-x-5 gap-y-1 text-muted-foreground">
        {said.map(([label, value]) => (
          <div key={label} className="flex gap-1.5">
            <dt>{label}</dt>
            <dd className="wrap-anywhere text-foreground">{value}</dd>
          </div>
        ))}
      </dl>
    </Part>
  )
}

function keyOf({ about, agentId }: Check) {
  const what = {
    use: () => about.case === "use" && about.value.usage,
    outage: () =>
      about.case === "outage" &&
      `${about.value.problem?.provider}/${about.value.model}/${about.value.effort}`,
    platform: () => about.case === "platform" && about.value.id,
    space: () => about.case === "space" && about.value.id,
    skills: () => "",
  }
  return `${about.case} ${agentId} ${about.case && what[about.case]()}`
}

/** A check as the user reads it, and where what is wrong is put right. */
interface Words {
  title: string
  state: ReactNode
  to?: Pick<LinkProps, "to" | "params" | "search"> & { label: string }
}

const written = ({ provider, model }: Target) => `${providerName(provider)} · ${plain(model)}`

function words(
  { about, agentId, ok }: Check,
  agents: Agent[],
  { providers }: GetModelsResponse,
): Words {
  const name = agents.find((a) => a.id === agentId)?.name ?? ""
  const its = { agentId }
  switch (about.case) {
    case "use": {
      const { usage, model, asChat } = about.value
      const use = purpose(usage as Use)
      const of = model && written(model)
      return {
        title: agentId ? m.use_of({ use, name }) : use,
        state: !of ? (
          // Without the others one can do.
          ok ? (
            m.status_unused()
          ) : (
            <span className="text-stuck">{m.status_no_model()}</span>
          )
        ) : (
          <>
            {asChat ? m.status_as_chat({ model: of }) : of}{" "}
            {!ok && <span className="text-stuck">{m.why_not_connected()}</span>}
          </>
        ),
        to:
          !of && providers.some((p) => p.connected)
            ? { to: "/admin/models", search: { choose: true }, label: m.models_choose() }
            : mending(model?.provider ?? "", ModelProblem_Kind.NOT_CONNECTED),
      }
    }
    case "outage": {
      const { problem, model, until } = about.value
      const { provider = "", kind = ModelProblem_Kind.UNSPECIFIED } = problem ?? {}
      const why = briefly(kind)
      return {
        title: model ? written({ provider, model }) : providerName(provider),
        state: (
          <span className="text-stuck">
            {until ? m.list_until({ why, time: when(timestampMs(until)) }) : why}
          </span>
        ),
        to: !model
          ? mending(provider, kind)
          : agentId
            ? { to: "/admin/agents/$agentId", params: its, label: m.timeline_show() }
            : { to: "/admin/models", label: m.timeline_show() },
      }
    }
    case "platform": {
      const { id, account, name: platform } = about.value
      const unpaired = !account!.problem && !account!.peer
      return {
        title: `${name} · ${platformName(platform)}`,
        state: (
          <>
            {called(account!)}{" "}
            {unpaired ? (
              <span className="text-stuck">{m.status_unpaired()}</span>
            ) : (
              <State
                of={account!}
                platform={platformName(platform)}
                troubles={id === "lark" ? larkTroubles : telegramTroubles}
              />
            )}
          </>
        ),
        to: {
          to: "/admin/agents/$agentId/im",
          params: its,
          search: unpaired ? { pair: id } : {},
          label: unpaired ? m.im_pair() : m.timeline_show(),
        },
      }
    }
    case "space":
      return {
        title: m.status_space({ name: about.value.place!.name }),
        state: <Word of={standing(about.value)} />,
        to: {
          to: "/admin/spaces/$spaceId",
          params: { spaceId: about.value.id },
          label: m.timeline_show(),
        },
      }
    case "skills": {
      const { problem, refused, kept } = about.value
      return {
        title: `${name} · ${m.skills_title()}`,
        state: ok ? (
          m.status_kept({ count: kept })
        ) : (
          <span className="text-stuck">
            {problem ? skillsProblem(problem) : m.status_refused({ count: refused })}
          </span>
        ),
        to: { to: "/admin/agents/$agentId/skills", params: its, label: m.timeline_show() },
      }
    }
    default:
      return { title: "", state: "" }
  }
}

function Open({ title, state, to }: Words) {
  const id = useId()
  const { label, ...where } = to!
  return (
    <div className={cn(lineOf, "flex-nowrap")}>
      <div className="min-w-0">
        <div id={id} className="wrap-anywhere">
          {title}
        </div>
        <div className="remark text-pretty wrap-anywhere text-muted-foreground">{state}</div>
      </div>
      <Link
        {...where}
        aria-describedby={id}
        className={cn(buttonVariants({ variant: "outline" }), "shrink-0 max-md:h-11")}
      >
        {label}
      </Link>
    </div>
  )
}

/** The model an agent last talked with, and, if that is not the first of its list, since
 * when and why. */
function Running({ of, agent }: { of: ModelInUse; agent?: Agent }) {
  const { model, lastAt, place, insteadOf, sinceStep, since } = of
  const absent = insteadOf && { model: written(insteadOf), why: briefly(insteadOf.why) }
  if (!agent) return null
  return (
    <div className={cn(lineOf, "flex-nowrap items-start")}>
      <Seal {...portraitOf(agent)} size={24} />
      <div className="grid min-w-0 flex-1 gap-0.5">
        <div className="flex flex-wrap items-baseline justify-between gap-x-4">
          <span className="wrap-anywhere">{agent.name}</span>
          {lastAt && (
            <span className="label text-muted-foreground">
              {m.status_last({ time: when(timestampMs(lastAt)) })}
            </span>
          )}
        </div>
        <div className="remark flex flex-wrap gap-x-3 text-muted-foreground">
          {model ? (
            <>
              <span className="wrap-anywhere">{written(model)}</span>
              {/* Without another that is absent, the list was changed since. */}
              {place !== 1 &&
                (absent ? (
                  <span className="text-caution">
                    {place > 0 ? m.status_place({ place }) : m.status_unlisted()}
                  </span>
                ) : (
                  <span>{place > 0 ? m.status_changed() : m.status_unlisted()}</span>
                ))}
            </>
          ) : (
            m.status_no_step()
          )}
        </div>
        {absent && (
          <div className="remark flex flex-wrap gap-x-3 text-muted-foreground">
            <span className="wrap-anywhere">
              {since
                ? m.status_since({ ...absent, time: when(timestampMs(since)) })
                : m.timeline_instead(absent)}
            </span>
            {since && (
              <Link
                to="/admin/agents/$agentId/timeline"
                params={{ agentId: agent.id }}
                search={{ step: Number(sinceStep) }}
                className="text-primary underline underline-offset-3 max-md:-my-2 max-md:py-2"
              >
                {m.contexts_step_link({ step: Number(sinceStep) })}
              </Link>
            )}
          </div>
        )}
      </div>
    </div>
  )
}
