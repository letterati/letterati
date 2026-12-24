import { timestampMs } from "@bufbuild/protobuf/wkt"
import { cn } from "cn"
import { ExternalLink } from "lucide-react"
import { type ReactNode, type SubmitEvent, useEffect, useId, useRef, useState } from "react"

import { Command } from "@/command"
import { span, useLeft } from "@/elapsed"
import { api, called, refusal, useAct } from "@/lib/im"
import { when } from "@/lib/when"
import { Actions, Why } from "@/models"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type CreateIMLinkResponse,
  type IMAccount,
  type IMPlatform,
  IMProblem as Problem,
} from "@rpc/letterati/v1/im_pb"
import { Step } from "@/space-state"
import { Button, buttonVariants } from "@/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"

interface Of {
  agent: Agent
  platform: IMPlatform
}

/** What an agent has on a messaging platform, and what can be done about it. */
export function PlatformPart({ agent, platform }: Of) {
  const { name, account } = platform
  return (
    <Part title={name}>
      <Card>
        {account ? (
          <Connected agent={agent} platform={platform} account={account} />
        ) : (
          <ol>
            <Step n={1} title={m.telegram_make()}>
              <p className="ui text-pretty text-muted-foreground">{m.telegram_make_how()}</p>
              <Actions>
                <Outside href="https://t.me/BotFather">{m.telegram_make_open()}</Outside>
              </Actions>
            </Step>
            <Step n={2} title={m.telegram_token()}>
              <Token agent={agent} platform={platform} />
            </Step>
            <Step n={3} title={m.im_pair()}>
              <p className="ui text-pretty text-muted-foreground">{m.im_pair_later()}</p>
            </Step>
          </ol>
        )}
      </Card>
    </Part>
  )
}

const troubles = {
  [Problem.IM_PROBLEM_UNSPECIFIED]: undefined,
  [Problem.IM_PROBLEM_REFUSED]: {
    word: m.im_refused,
    text: m.telegram_refused_text,
    tone: "text-stuck",
  },
  [Problem.IM_PROBLEM_ELSEWHERE]: {
    word: m.im_elsewhere,
    text: m.telegram_elsewhere_text,
    tone: "text-stuck",
  },
  [Problem.IM_PROBLEM_DIVERTED]: {
    word: m.im_diverted,
    text: m.telegram_diverted_text,
    tone: "text-stuck",
  },
  // It mends itself, or not at all from here.
  [Problem.IM_PROBLEM_AWAY]: { word: m.im_away, text: m.telegram_away_text, tone: "text-fault" },
}

function Connected({ agent, platform, account }: Of & { account: IMAccount }) {
  const [open, setOpen] = useState<"token" | "disconnect">()
  const { name } = platform
  const { pairedAt, detail } = account
  const trouble = troubles[account.problem]
  const close = () => setOpen(undefined)
  return (
    <>
      <Entry
        title={called(account)}
        text={
          <span className={trouble?.tone ?? "text-done"}>
            {trouble ? trouble.word({ platform: name }) : m.provider_connected()}
          </span>
        }
        actions={
          !open && (
            <>
              <Button variant="ghost" className="max-md:h-11" onClick={() => setOpen("token")}>
                {m.telegram_change()}
              </Button>
              <Button
                variant="outline"
                className="max-md:h-11"
                onClick={() => setOpen("disconnect")}
              >
                {m.provider_disconnect()}
              </Button>
            </>
          )
        }
      >
        {trouble && (
          <div role="alert" className="grid gap-1">
            <p className="ui text-pretty">{trouble.text()}</p>
            {detail && <p className="caption wrap-anywhere text-muted-foreground">{detail}</p>}
          </div>
        )}
        {open === "token" && <Token agent={agent} platform={platform} close={close} />}
        {open === "disconnect" && <Disconnect agent={agent} platform={platform} close={close} />}
      </Entry>
      {/* A link that was opened is of no use any more. */}
      <Pairing
        key={pairedAt ? timestampMs(pairedAt) : ""}
        agent={agent}
        platform={platform}
        account={account}
      />
    </>
  )
}

/** The bot or the user there, what can be done about them, and below it what
 * else there is to say. */
const Entry = ({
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

/** The token of a bot: the first one, or another in its place. */
function Token({ agent, platform: { name }, close }: Of & { close?(): void }) {
  const id = useId()
  const field = useRef<HTMLInputElement>(null)
  const [token, setToken] = useState("")
  const connect = useAct(() => api.connectTelegram({ agentId: agent.id, token }))
  const wrong = connect.error && refusal(connect.error, name)
  const change = !!close

  useEffect(() => {
    if (change) field.current?.focus()
  }, [change])

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (!token.trim()) return field.current?.focus()
    connect.mutate(undefined, { onSuccess: close })
  }

  return (
    <form onSubmit={submit} className="grid gap-3">
      <Field data-invalid={!!wrong || undefined}>
        <FieldLabel htmlFor={id}>{m.telegram_token_label()}</FieldLabel>
        <Input
          ref={field}
          id={id}
          type="password"
          autoComplete="off"
          value={token}
          onChange={(e) => {
            setToken(e.target.value)
            if (wrong) connect.reset()
          }}
          aria-invalid={!!wrong || undefined}
          aria-describedby={`${id}-note`}
          className="code max-md:h-11"
        />
        {wrong && <FieldError>{wrong}</FieldError>}
        <FieldDescription id={`${id}-note`}>
          {change ? m.telegram_change_note() : m.telegram_token_note()}
        </FieldDescription>
      </Field>
      <Actions>
        <Button type="submit" className="max-md:h-11" disabled={connect.isPending}>
          {connect.isPending ? m.im_checking({ platform: name }) : m.provider_connect()}
        </Button>
        {close && (
          <Button variant="ghost" className="max-md:h-11" onClick={close}>
            {m.im_leave()}
          </Button>
        )}
      </Actions>
    </form>
  )
}

function Disconnect({ agent, platform: { id, name }, close }: Of & { close(): void }) {
  const change = useAct(() => api.disconnectIM({ agentId: agent.id, platform: id }))
  return (
    <>
      <p className="ui text-pretty">{m.telegram_disconnect_text()}</p>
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

/** Who the user is there. The core shows it once the link was opened. */
function Pairing({
  agent,
  platform: { id, name },
  account: { peer, pairedAt },
}: Of & { account: IMAccount }) {
  const at = { agentId: agent.id, platform: id }
  const link = useAct(() => api.createIMLink(at))
  const unpair = useAct(() => api.unpairIM(at))
  const error = link.error ?? unpair.error
  const make = (word: string, variant: "default" | "ghost") => (
    <Button
      variant={variant}
      className="max-md:h-11"
      disabled={link.isPending}
      onClick={() => link.mutate(undefined)}
    >
      {word}
    </Button>
  )
  return (
    <Entry
      title={peer ? called(peer) : m.im_pair()}
      text={
        peer && pairedAt
          ? m.im_paired({ time: when(timestampMs(pairedAt)) })
          : m.im_unpaired({ name: agent.name })
      }
      actions={
        peer ? (
          <>
            {!link.data && make(m.im_pair_again(), "ghost")}
            <Button
              variant="outline"
              className="max-md:h-11"
              disabled={unpair.isPending}
              onClick={() => unpair.mutate(undefined)}
            >
              {m.im_unpair()}
            </Button>
          </>
        ) : (
          !link.data && make(m.im_link(), "default")
        )
      }
    >
      {error && <Why reason={{ text: refusal(error, name) }} />}
      {link.data && (
        <Opening
          key={link.data.url}
          link={link.data}
          platform={name}
          peer={peer && called(peer)}
          again={make(m.im_link_again(), "ghost")}
        />
      )}
    </Entry>
  )
}

/** A link to pair with, for as long as it holds. */
function Opening({
  link: { url, expiresAt },
  platform,
  peer,
  again,
}: {
  link: CreateIMLinkResponse
  platform: string
  /** Who is paired until it is opened. */
  peer?: string
  again: ReactNode
}) {
  const left = useLeft(expiresAt ? timestampMs(expiresAt) : 0)
  if (left <= 0)
    return (
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <p className="ui text-caution">{m.im_link_over()}</p>
        {again}
      </div>
    )
  return (
    <>
      <p className="ui text-pretty">{m.telegram_link_how()}</p>
      <Command>{url}</Command>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Outside href={url}>{m.im_link_open({ platform })}</Outside>
        {/* Nobody wants every second of it read out. */}
        <span aria-hidden className="label text-muted-foreground tabular-nums">
          {m.im_link_left({ time: span(left) })}
        </span>
      </div>
      {peer && (
        <p className="caption text-pretty text-muted-foreground">{m.im_link_until({ peer })}</p>
      )}
    </>
  )
}

const Outside = ({ href, children }: { href: string; children: ReactNode }) => (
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
