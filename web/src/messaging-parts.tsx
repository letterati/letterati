import { cn } from "cn"
import { ExternalLink } from "lucide-react"
import type { ReactNode } from "react"

import { api, refusal, useAct } from "@/lib/im"
import { Actions, Why } from "@/models"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import { type IMAccount, type IMPlatform, IMProblem as Problem } from "@rpc/letterati/v1/im_pb"
import { Button, buttonVariants } from "@/ui/button"

/** What the parts of all platforms are made of. */
export interface Of {
  agent: Agent
  platform: IMPlatform
}

/** What to say of whatever is in the way, as it is on one platform. */
export type Troubles = Partial<
  Record<Problem, { word(of: { platform: string }): string; text(): string }>
>

/** Whether an account receives, in a word. */
export function State({
  of: { problem },
  platform,
  troubles,
}: {
  of: IMAccount
  platform: string
  troubles: Troubles
}) {
  const trouble = troubles[problem]
  if (!trouble) return <span className="text-done">{m.provider_connected()}</span>
  // That one mends itself, or not at all from here.
  const tone = problem === Problem.IM_PROBLEM_AWAY ? "text-fault" : "text-stuck"
  return <span className={tone}>{trouble.word({ platform })}</span>
}

/** What can be done about it when it does not. */
export function Stuck({
  of: { problem, detail },
  troubles,
}: {
  of: IMAccount
  troubles: Troubles
}) {
  const trouble = troubles[problem]
  if (!trouble) return null
  return (
    <div role="alert" className="grid gap-1">
      <p className="ui text-pretty">{trouble.text()}</p>
      {detail && <p className="caption wrap-anywhere text-muted-foreground">{detail}</p>}
    </div>
  )
}

/** That the bot is not called as its agent is, since the platform did not take that. */
export function Misnamed({
  agent: { name },
  platform: { name: platform },
  of: { misnamed, nameDetail },
}: Of & { of: IMAccount }) {
  if (!misnamed) return null
  return <Unlike text={m.im_misnamed({ name, platform })} detail={nameDetail} />
}

/** That the bot does not have its agent's avatar, since the platform did not take that. */
export function OtherAvatar({
  agent: { name },
  platform: { name: platform },
  of: { avatarBehind, avatarDetail },
}: Of & { of: IMAccount }) {
  if (!avatarBehind) return null
  return <Unlike text={m.im_avatar_behind({ name, platform })} detail={avatarDetail} />
}

const Unlike = ({ text, detail }: { text: string; detail: string }) => (
  <div className="grid gap-1">
    <p className="ui text-pretty">{text}</p>
    {detail && <p className="caption wrap-anywhere text-muted-foreground">{detail}</p>}
  </div>
)

/** The bot or the user there, what can be done about them, and below it what
 * else there is to say. */
export const Entry = ({
  title,
  text,
  actions,
  children,
}: {
  title: string
  text: ReactNode
  actions: ReactNode
  children?: ReactNode
}) => (
  <div className="grid grid-cols-[minmax(0,1fr)] gap-3 border-t px-4.5 py-3 first:border-t-0">
    <div className="ui flex min-h-9 flex-wrap items-center justify-between gap-x-4 gap-y-2">
      <div className="min-w-0">
        <div className="wrap-anywhere">{title}</div>
        <div className="caption text-pretty text-muted-foreground">{text}</div>
      </div>
      <div className="flex flex-wrap gap-2 empty:hidden">{actions}</div>
    </div>
    {children}
  </div>
)

/** Asks once more. The children say what becomes of it. */
export function Disconnect({
  agent,
  platform: { id, name },
  close,
  children,
}: Of & { close(): void; children: ReactNode }) {
  const change = useAct(() => api.disconnectIM({ agentId: agent.id, platform: id }))
  return (
    <>
      {children}
      {change.error && <Why reason={{ text: refusal(change.error, name) }} />}
      <Actions>
        <Button
          variant="destructive"
          className="max-md:h-11"
          disabled={change.isPending}
          onClick={() => change.mutate(undefined)}
        >
          {m.provider_disconnect_yes({ provider: name })}
        </Button>
        <Button variant="ghost" className="max-md:h-11" onClick={close}>
          {m.provider_keep()}
        </Button>
      </Actions>
    </>
  )
}

export const Outside = ({ href, children }: { href: string; children: ReactNode }) => (
  <a
    href={href}
    target="_blank"
    rel="noreferrer"
    className={cn(buttonVariants({ variant: "outline" }), "max-md:h-11")}
  >
    {children}
    <ExternalLink />
  </a>
)
