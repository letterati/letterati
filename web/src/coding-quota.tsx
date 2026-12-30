import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Code, ConnectError } from "@connectrpc/connect"
import { cn } from "cn"
import { RefreshCw } from "lucide-react"
import { useEffect, useState } from "react"

import { Part, Together } from "@/aside-part"
import { ReadAt, Tool } from "@/aside-work"
import { counts, groupsOf, leftOf, useAccount, useAccountAgain, useModel } from "@/lib/quota"
import { span, when } from "@/lib/when"
import { m } from "@/paraglide/messages"
import {
  type CodingAgent,
  type CodingQuota,
  CodingUnknown as Unknown,
  CodingVendor,
} from "@rpc/letterati/v1/coding_agents_pb"

/** Why a quota could not be found out. */
export const why: Partial<Record<Unknown, () => string>> = {
  [Unknown.TOO_OFTEN]: m.quota_too_often,
  [Unknown.SIGNED_OUT]: m.quota_signed_out,
  [Unknown.NOT_ALLOWED]: m.quota_not_allowed,
  [Unknown.LATE]: m.quota_late,
  [Unknown.NETWORK]: m.quota_network,
}

/** How much is left of the quota of the account that a coding agent works with, in the
 * details of its room. */
export function Quota({
  room,
  coding,
  shown,
}: {
  room: string
  coding: Pick<CodingAgent, "vendor" | "spaceId" | "settings">
  shown: boolean
}) {
  // Pi has no account of its own that could be asked for.
  const asks = shown && coding.vendor !== CodingVendor.PI
  const { data, error, isPending } = useAccount(room, asks)
  const again = useAccountAgain(room)
  const model = useModel(room, coding, asks)
  if (coding.vendor === CodingVendor.PI) return null
  const { account, unknown = Unknown.UNSPECIFIED } = data ?? {}
  // That the machine is away, or that there is nobody signed in, is told elsewhere.
  const code = error && ConnectError.from(error).code
  if (!account && (code === Code.FailedPrecondition || code === Code.NotFound)) return null
  if (account && unknown === Unknown.UNSPECIFIED && !account.signedIn) return null
  if (unknown === Unknown.NO_WAY) return null

  const { quotas = [], plan = "", byUse = false, at } = account ?? {}
  const failed = !!again.error || !!error || unknown !== Unknown.UNSPECIFIED
  return (
    <Together>
      <Part
        title={
          byUse
            ? m.quota_some()
            : plan
              ? m.quota_title_plan({ plan: called(plan) })
              : m.quota_title()
        }
        beside={
          !byUse && (
            <span className="-mr-1.5 flex items-center gap-1 text-muted-foreground max-md:-mr-3.5 pointer-coarse:-mr-3.5">
              {quotas.length > 0 && at && <ReadAt at={at} />}
              <Tool
                label={m.quota_read_again()}
                disabled={isPending || again.isPending}
                onClick={() => again.mutate()}
              >
                <RefreshCw />
              </Tool>
            </span>
          )
        }
      >
        {byUse && <p className="ui pb-1.5">{m.quota_by_use()}</p>}
        {isPending && (
          <output className="remark pb-1.5 text-muted-foreground">{m.quota_looking()}</output>
        )}
        {failed && !isPending && (
          <output className="remark pb-1.5 text-pretty text-muted-foreground">
            {(why[unknown] ?? m.quota_failed)()}
          </output>
        )}
        <Windows quotas={quotas} model={model} />
      </Part>
    </Together>
  )
}

/** All of a quota, by the groups of models that it is for. */
export function Windows({
  quotas,
  model = "",
}: {
  quotas: CodingQuota[]
  /** The one that is in use. */
  model?: string
}) {
  if (quotas.length === 0) return null
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4 pb-1.5">
      {groupsOf(quotas).map(({ name, quotas: all }) => (
        <div key={name} className="grid grid-cols-[minmax(0,1fr)] gap-2.5">
          {name && (
            <p className="label flex items-baseline justify-between gap-3">
              <span className="truncate">{name}</span>
              {counts(name, model) && (
                <span className="caption shrink-0 text-muted-foreground">{m.quota_now()}</span>
              )}
            </p>
          )}
          {all.map((q) => (
            <Left key={q.minutes} quota={q} />
          ))}
        </div>
      ))}
    </div>
  )
}

/** What a time is called for which there is a quota. */
export const windowOf = ({ minutes }: Pick<CodingQuota, "minutes">) =>
  minutes === 7 * 24 * 60 ? m.quota_week() : minutes > 0 ? span(minutes * 60) : m.quota_some()

/** How a share is shown of which little is left. */
export const lowOf = (left: number) => (left <= 10 ? "stuck" : left <= 30 ? "caution" : undefined)

/** One time for which there is a quota: how much is left of it, and until when. */
function Left({ quota }: { quota: CodingQuota }) {
  const { resetsAt } = quota
  const now = useMinute()
  const left = leftOf(quota)
  const low = lowOf(left)
  const at = resetsAt && timestampMs(resetsAt)
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-1.5">
      <p className="ui flex items-baseline gap-2">
        <span className="shrink-0">{windowOf(quota)}</span>
        {at && (
          <span title={when(at)} className="caption min-w-0 truncate text-muted-foreground">
            {at > now ? m.quota_resets({ time: span(roughly(at - now)) }) : m.quota_reset()}
          </span>
        )}
        <span
          className={cn(
            "ml-auto shrink-0 tabular-nums",
            low === "stuck" && "text-stuck",
            low === "caution" && "text-caution",
          )}
        >
          <span aria-hidden>{left}%</span>
          <span className="sr-only">{m.quota_left({ left })}</span>
        </span>
      </p>
      <div aria-hidden className="h-1.5 bg-border">
        <div
          className={cn(
            "h-full",
            low === "stuck" ? "bg-stuck" : low === "caution" ? "bg-caution" : "bg-muted-foreground",
          )}
          style={{ width: `${left}%` }}
        />
      </div>
    </div>
  )
}

/** The names of plans are made for programs, such as pro or team_plus. */
export const called = (plan: string) =>
  plan.charAt(0).toUpperCase() + plan.slice(1).replaceAll("_", " ")

/** In seconds, and no more exactly than one wants to know it: minutes within a day, and
 * then hours. */
function roughly(ms: number) {
  const unit = ms < 24 * 3_600_000 ? 60 : 3_600
  return Math.max(1, Math.round(ms / 1000 / unit)) * unit
}

/** The time, which goes on by the minute. */
function useMinute() {
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 60_000)
    return () => clearInterval(timer)
  }, [])
  return now
}
