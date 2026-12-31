import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createFileRoute, Link } from "@tanstack/react-router"
import { ChevronRight } from "lucide-react"
import { cn } from "cn"
import { type ReactNode, useState } from "react"

import { Beside, Column, lit, ringed, useColumns, walk } from "@/columns"
import { useAgents } from "@/lib/agents"
import { platformName } from "@/lib/im"
import { explain, firstOf, providerName, troubleOf, useModels } from "@/lib/models"
import { useNotices } from "@/lib/notices"
import { when } from "@/lib/when"
import { mending } from "@/mending"
import { Card, Page } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { PlaceLink } from "@/place"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  Defect_Kind,
  type Notice,
  type NoticePlace,
  type NoticeSending,
  NoticeSending_State,
  UnsavedFile_Why,
} from "@rpc/letterati/v1/notices_pb"
import { buttonVariants } from "@/ui/button"

export const Route = createFileRoute("/admin/notices")({
  component: Notices,
  // The one that is looked at closely.
  validateSearch: ({ notice }: Record<string, unknown>): { notice?: string } =>
    typeof notice === "string" && notice ? { notice } : {},
})

/** What there was, the latest first. With room beside them they are told in short, and one of
 * them in full; with less, each in full. */
function Notices() {
  const { data, error, refetch } = useNotices()
  const { notice } = Route.useSearch()
  const columns = useColumns()
  const all = data?.notices ?? []
  const chosen = all.find((n) => n.id === notice) ?? all[0]
  return (
    <Page title={m.notices_title()} back="/admin" columns>
      {error && !data && (
        <div className="lg:p-4.5">
          <ReadFailed again={refetch} />
        </div>
      )}
      {data && !chosen && (
        <p className="ui text-muted-foreground lg:px-4.5 lg:py-3">{m.notices_none()}</p>
      )}
      {chosen &&
        (columns === 1 ? (
          <Card>
            {all.map((one) => (
              <div key={one.id} className="border-t px-4.5 py-3.5 first:border-t-0">
                <Whole of={one} />
              </div>
            ))}
          </Card>
        ) : (
          <Beside>
            <Column place={1} label={m.notices_title()} onKeyDown={(event) => walk(event, true)}>
              {all.map((one) => (
                <Short key={one.id} of={one} chosen={one === chosen} />
              ))}
            </Column>
            <Column
              // Each is read from its beginning.
              key={chosen.id}
              place={2}
              label={words(chosen).title}
            >
              <div className="px-4.5 py-3.5">
                <Whole of={chosen} open />
              </div>
            </Column>
          </Beside>
        ))}
    </Page>
  )
}

function Short({ of, chosen }: { of: Notice; chosen: boolean }) {
  const agent = useAgents()?.find((a) => a.id === of.agentId)
  const { title, text } = words(of)
  return (
    <Link
      to="."
      search={{ notice: of.id }}
      replace
      resetScroll={false}
      data-line={of.id}
      aria-current={chosen || undefined}
      className={cn("ui grid gap-0.5 border-b px-4.5 py-3", ringed, lit(chosen))}
    >
      <span className="flex items-baseline justify-between gap-3">
        <span className="flex min-w-0 items-baseline gap-3">
          <span className="ui-strong truncate">{title}</span>
          {agent && <span className="label truncate text-muted-foreground">{agent.name}</span>}
        </span>
        <span className="label shrink-0 text-muted-foreground tabular-nums">
          {when(timestampMs(of.lastAt!), "short")}
        </span>
      </span>
      <span className="line-clamp-2 wrap-anywhere text-muted-foreground">{text}</span>
    </Link>
  )
}

const link =
  "text-primary underline underline-offset-3 wrap-anywhere max-md:-my-2 max-md:inline-block max-md:py-3"

/** All there is to one. open says that the technical details are to be seen at once. */
function Whole({ of, open }: { of: Notice; open?: boolean }) {
  const agent = useAgents()?.find((a) => a.id === of.agentId)
  const { title, text } = words(of)
  const { about, count } = of
  const first = count > 1 && when(timestampMs(of.firstAt!))
  return (
    <div className={cn("grid grid-cols-[minmax(0,1fr)]", open ? "gap-3" : "gap-1.5")}>
      <p className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
        <span className="ui-strong">{title}</span>
        {first && (
          <span className="label text-muted-foreground tabular-nums">
            {/* How often there was passing on stands in the text. */}
            {about.case === "passing"
              ? m.notice_first({ time: first })
              : m.notice_count({ count, time: first })}
          </span>
        )}
        <span className="label ml-auto text-muted-foreground">{when(timestampMs(of.lastAt!))}</span>
      </p>
      <p className="ui text-pretty wrap-anywhere">{text}</p>
      {about.case === "passing" && (
        <p className="ui flex flex-wrap gap-x-4 gap-y-1">
          {[about.value.one, about.value.other].map(
            (place) => place && <Place key={place.roomId} of={place} agentId={of.agentId} />,
          )}
        </p>
      )}
      <Todo of={of} agent={agent} />
      <p className="label flex flex-wrap items-baseline gap-x-3 gap-y-1 text-muted-foreground">
        {agent && (
          <Link to="/admin/agents/$agentId" params={{ agentId: agent.id }} className={link}>
            {agent.name}
          </Link>
        )}
        {about.case === "leftMachine" && about.value.spaceId && (
          <Link
            to="/admin/spaces/$spaceId"
            params={{ spaceId: about.value.spaceId }}
            className={link}
          >
            {about.value.spaceName}
          </Link>
        )}
        <span>{sent(of.sending)}</span>
      </p>
      <Details of={of} open={open} />
    </div>
  )
}

/** What there is to do about it, or where to look into it. */
function Todo({ of: { about, lastAt }, agent }: { of: Notice; agent?: Agent }) {
  const { data: models } = useModels()
  if (about.case === "unanswered") {
    const { provider, kind } = about.value
    // It tells of what was. Only what still waits for the user has something to press.
    if (!models || (provider && !troubleOf({ provider, model: "" }, models)?.stuck)) return null
    if (!provider && firstOf(models)) return null
    const { label, ...where } = provider
      ? mending(provider, kind)
      : ({ to: "/admin/models", search: { choose: true }, label: m.models_choose() } as const)
    return (
      <Link
        {...where}
        className={cn(
          buttonVariants({ variant: "outline" }),
          "my-1 justify-self-start max-md:h-11",
        )}
      >
        {label}
      </Link>
    )
  }
  const there =
    about.case === "defect" && agent ? (
      <Link
        to="/admin/agents/$agentId/timeline"
        params={{ agentId: agent.id }}
        // To the end of the minute, as a time that one chooses there.
        search={{ until: Math.floor(timestampMs(lastAt!) / 60_000) * 60_000 + 59_999 }}
        className={link}
      >
        {m.contexts_in_timeline()}
      </Link>
    ) : (
      about.case === "passkeyChange" && (
        <Link to="/settings" className={link}>
          {m.nav_settings()}
        </Link>
      )
    )
  return there && <p className="ui">{there}</p>
}

function Place({ of, agentId }: { of: NoticePlace; agentId: string }) {
  return of.roomId ? (
    <PlaceLink agentId={agentId} id={of.roomId} of={of} className={link} />
  ) : (
    <Link to="/agents/$agentId" params={{ agentId }} className={link}>
      {m.notice_main()}
    </Link>
  )
}

/** What helps somebody who looks into it, which is not read before. */
function Details({ of: { details }, open = false }: { of: Notice; open?: boolean }) {
  const [shown, setShown] = useState(open)
  const all: [string, ReactNode][] = [
    [m.notice_error(), details?.error],
    [m.notice_tool(), details?.tool],
    [m.notice_provider(), details?.provider && providerName(details.provider)],
    [m.notice_status(), details?.httpStatus],
    [m.notice_code(), details?.code],
    [m.notice_request(), details?.requestId],
    [m.space_kibotos_id(), details?.workspaceId],
    [m.notice_trace(), details?.trace.join("\n")],
    [m.notice_error_id(), details?.errorId],
  ]
  const known = all.filter(([, value]) => value)
  if (known.length === 0) return null
  return (
    <div>
      <button
        type="button"
        aria-expanded={shown}
        onClick={() => setShown(!shown)}
        className="label -mb-1.5 -ml-1 flex h-8 items-center gap-1.5 pr-2 text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring max-md:h-11"
      >
        <ChevronRight className={cn("size-4 shrink-0", shown && "rotate-90")} />
        {m.notice_details()}
      </button>
      {shown && (
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-5 gap-y-1.5 bg-muted px-4 py-3">
          {known.map(([label, value]) => (
            <div key={label} className="contents">
              <dt className="label text-muted-foreground">{label}</dt>
              <dd className="code wrap-anywhere whitespace-pre-wrap">{value}</dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  )
}

function words({ about, details }: Notice): { title: string; text: string } {
  switch (about.case) {
    case "unanswered":
      return {
        title: m.notice_unanswered(),
        text: m.notice_unanswered_text({ reason: explain(about.value).text }),
      }
    case "defect":
      return {
        title: m.notice_defect(),
        text:
          about.value.kind === Defect_Kind.TOOL
            ? m.notice_defect_tool({ tool: details?.tool ?? "" })
            : about.value.kind === Defect_Kind.CUT
              ? m.notice_defect_cut()
              : m.notice_defect_wake(),
      }
    case "unsavedFile": {
      const say = {
        [UnsavedFile_Why.UNSPECIFIED]: m.notice_file_not_fetched,
        [UnsavedFile_Why.PLATFORM_LIMIT]: m.notice_file_platform_limit,
        [UnsavedFile_Why.OWN_LIMIT]: m.notice_file_own_limit,
        [UnsavedFile_Why.NOT_FETCHED]: m.notice_file_not_fetched,
      }[about.value.why]
      return { title: m.notice_file(), text: say({ platform: platformName(about.value.platform) }) }
    }
    case "leftMachine":
      return about.value.deleting
        ? { title: m.notice_machine_delete(), text: m.notice_machine_delete_text() }
        : { title: m.notice_machine_stop(), text: m.notice_machine_stop_text() }
    case "passing":
      return {
        title: m.notice_passing(),
        text: m.notice_passing_text({ count: about.value.passes }),
      }
    case "passkeyChange": {
      const say = about.value.deleted ? m.notice_passkey_deleted : m.notice_passkey_added
      return { title: m.notice_passkey(), text: say({ name: about.value.name }) }
    }
    default:
      return { title: m.notice_defect(), text: "" }
  }
}

function sent(sending: NoticeSending | undefined) {
  if (!sending) return m.notice_only_here()
  const say = {
    [NoticeSending_State.UNSPECIFIED]: m.notice_not_sent,
    [NoticeSending_State.WAITING]: m.notice_waiting,
    [NoticeSending_State.SENT]: m.notice_sent,
    [NoticeSending_State.FAILED]: m.notice_not_sent,
  }[sending.state]
  return say({ platform: platformName(sending.platform) })
}
