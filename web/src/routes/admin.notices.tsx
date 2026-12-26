import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createFileRoute, Link } from "@tanstack/react-router"
import { ChevronRight } from "lucide-react"
import { cn } from "cn"
import { type ReactNode, useState } from "react"

import { useAgents } from "@/lib/agents"
import { platformName } from "@/lib/im"
import { explain, providerName } from "@/lib/models"
import { useNotices } from "@/lib/notices"
import { when } from "@/lib/when"
import { Card, Page } from "@/page"
import { m } from "@/paraglide/messages"
import {
  Defect_Kind,
  type Notice,
  type NoticePlace,
  type NoticeSending,
  NoticeSending_State,
  UnsavedFile_Why,
} from "@rpc/letterati/v1/notices_pb"

export const Route = createFileRoute("/admin/notices")({ component: Notices })

function Notices() {
  const { data, error } = useNotices()
  return (
    <Page title={m.notices_title()} back="/admin">
      {error && !data && <p className="ui text-stuck">{m.notices_failed()}</p>}
      {data?.notices.length === 0 && <p className="ui text-muted-foreground">{m.notices_none()}</p>}
      {!!data?.notices.length && (
        <Card>
          {data.notices.map((notice) => (
            <Entry key={notice.id} of={notice} />
          ))}
        </Card>
      )}
    </Page>
  )
}

const link =
  "text-primary underline underline-offset-3 wrap-anywhere max-md:-my-2 max-md:inline-block max-md:py-3"

function Entry({ of }: { of: Notice }) {
  const agent = useAgents()?.find((a) => a.id === of.agentId)
  const { title, text } = words(of)
  const { about, count } = of
  const first = count > 1 && when(timestampMs(of.firstAt!))
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-1.5 border-t px-4.5 py-3.5 first:border-t-0">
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
      <Details of={of} />
    </div>
  )
}

function Place({ of, agentId }: { of: NoticePlace; agentId: string }) {
  const { roomId, topic } = of
  if (of.private)
    return (
      <Link
        to="/agents/$agentId/contacts/$contactId"
        params={{ agentId, contactId: roomId }}
        className={link}
      >
        {m.private_with({ name: topic })}
      </Link>
    )
  return roomId ? (
    <Link to="/rooms/$roomId" params={{ roomId }} className={link}>
      {topic}
    </Link>
  ) : (
    <Link to="/agents/$agentId" params={{ agentId }} className={link}>
      {m.notice_main()}
    </Link>
  )
}

/** What helps somebody who looks into it, which is not read before. */
function Details({ of: { details } }: { of: Notice }) {
  const [shown, setShown] = useState(false)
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
