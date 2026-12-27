import { timestampMs } from "@bufbuild/protobuf/wkt"
import { type ReactNode, useState } from "react"

import { span, useLeft } from "@/elapsed"
import { api, refusal, useAct } from "@/lib/im"
import { when } from "@/lib/when"
import {
  Disconnect,
  Entry,
  Misnamed,
  type Of,
  OtherAvatar,
  Outside,
  State,
  Stuck,
  type Troubles,
} from "@/messaging-parts"
import { Actions, Why } from "@/models"
import { m } from "@/paraglide/messages"
import { QR } from "@/qr"
import {
  type IMAccount,
  IMProblem as Problem,
  type IMScan,
  IMScan_State as Scan,
} from "@rpc/letterati/v1/im_pb"
import { Button } from "@/ui/button"

export const larkTroubles: Troubles = {
  [Problem.IM_PROBLEM_REFUSED]: { word: m.lark_refused, text: m.lark_refused_text },
  [Problem.IM_PROBLEM_ELSEWHERE]: { word: m.im_elsewhere, text: m.lark_elsewhere_text },
  [Problem.IM_PROBLEM_AWAY]: { word: m.im_away, text: m.lark_away_text },
  [Problem.IM_PROBLEM_DISABLED]: { word: m.lark_disabled, text: m.lark_disabled_text },
  [Problem.IM_PROBLEM_UNAPPROVED]: { word: m.lark_unapproved, text: m.lark_unapproved_text },
}

/** A bot that is made by scanning a code. Whoever scans it is paired with it. */
export function Lark({ agent, platform }: Of) {
  const { account, scan } = platform
  const begin = useAct(() => api.beginLarkScan({ agentId: agent.id }))
  const make = (word: string, variant: "default" | "ghost" = "default") => (
    <Button
      variant={variant}
      className="max-md:h-11"
      disabled={begin.isPending}
      onClick={() => begin.mutate(undefined)}
    >
      {begin.isPending ? m.im_checking({ platform: platform.name }) : word}
    </Button>
  )
  const body = (
    <>
      {begin.error && <Why reason={{ text: refusal(begin.error, platform.name) }} />}
      {scan && (
        <Code
          key={scan.url}
          scan={scan}
          platform={platform.name}
          again={make(m.lark_again(), account ? "ghost" : "default")}
        />
      )}
    </>
  )
  if (account)
    return (
      <Connected
        agent={agent}
        platform={platform}
        account={account}
        again={!scan && make(m.lark_scan_again(), "ghost")}
        scanning={scan?.state === Scan.WAITING}
      >
        {body}
      </Connected>
    )
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-4.5 py-3.5">
      <p className="ui text-pretty">{m.lark_how({ name: agent.name })}</p>
      {body}
      {!scan && <Actions>{make(m.lark_show())}</Actions>}
    </div>
  )
}

function Connected({
  agent,
  platform,
  account,
  again,
  scanning,
  children,
}: Of & {
  account: IMAccount
  /** To scan again, when that is not being done. */
  again: ReactNode
  scanning: boolean
  children: ReactNode
}) {
  const [leaving, setLeaving] = useState(false)
  const { name, pairedAt } = account
  return (
    <Entry
      title={name || agent.name}
      text={
        <span className="flex flex-wrap gap-x-3">
          <State of={account} platform={platform.name} troubles={larkTroubles} />
          {pairedAt && <span>{m.im_paired({ time: when(timestampMs(pairedAt)) })}</span>}
        </span>
      }
      actions={
        !leaving && (
          <>
            {again}
            <Button variant="outline" className="max-md:h-11" onClick={() => setLeaving(true)}>
              {m.provider_disconnect()}
            </Button>
          </>
        )
      }
    >
      <Stuck of={account} troubles={larkTroubles} />
      <Misnamed agent={agent} platform={platform} of={account} />
      <OtherAvatar agent={agent} platform={platform} of={account} />
      {leaving ? (
        <Disconnect agent={agent} platform={platform} close={() => setLeaving(false)}>
          <p className="ui text-pretty">{m.lark_disconnect_text()}</p>
          <Consoles platform={platform.name} app={account.account} />
        </Disconnect>
      ) : (
        <>
          {scanning && (
            <p className="ui text-pretty">{m.lark_until({ bot: name || agent.name })}</p>
          )}
          {children}
          {scanning && <Consoles platform={platform.name} app={account.account} />}
        </>
      )}
    </Entry>
  )
}

/** Where the user has the app that was made for them. Both, when nobody knows
 * which of the two it is. */
const Consoles = ({ platform, app }: { platform: string; app: string }) => (
  <Actions>
    {platform !== "Lark" && (
      <Outside href={`https://open.feishu.cn/app/${encodeURIComponent(app)}/baseinfo`}>
        {m.lark_console_cn()}
      </Outside>
    )}
    {platform !== m.im_feishu() && (
      <Outside href={`https://open.larksuite.com/app/${encodeURIComponent(app)}/baseinfo`}>
        {m.lark_console()}
      </Outside>
    )}
  </Actions>
)

const ends: Partial<Record<Scan, () => string>> = {
  [Scan.EXPIRED]: m.lark_over,
  [Scan.DECLINED]: m.lark_declined,
  [Scan.FAILED]: m.lark_failed,
}

/** The code, for as long as it holds, and then how it ended. */
function Code({
  scan: { url, expiresAt, state },
  platform,
  again,
}: {
  scan: IMScan
  platform: string
  again: ReactNode
}) {
  const left = useLeft(expiresAt ? timestampMs(expiresAt) : 0)
  // The core says so a moment later.
  const over = ends[state] ?? (left <= 0 ? m.lark_over : undefined)
  if (over)
    return (
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <output className="ui text-pretty text-caution">{over()}</output>
        {again}
      </div>
    )
  return (
    <>
      <p className="ui text-pretty">{m.lark_scan_how()}</p>
      {/* Nobody can scan the phone in their hand. */}
      <div className="flex flex-col gap-3 max-md:flex-col-reverse">
        <QR label={m.lark_code()}>{url}</QR>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <Outside href={url}>{m.im_link_open({ platform })}</Outside>
          {/* Nobody wants every second of it read out. */}
          <span aria-hidden className="label text-muted-foreground tabular-nums">
            {m.lark_left({ time: span(left) })}
          </span>
        </div>
      </div>
    </>
  )
}
