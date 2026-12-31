import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useNavigate } from "@tanstack/react-router"
import { type ReactNode, type SubmitEvent, useEffect, useId, useRef, useState } from "react"

import { Asking } from "@/asking"
import { Command } from "@/command"
import { span, useLeft } from "@/elapsed"
import { api, called, refusal, useAct } from "@/lib/im"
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
import {
  type CreateIMLinkResponse,
  type IMAccount,
  IMProblem as Problem,
} from "@rpc/letterati/v1/im_pb"
import { Step } from "@/space-state"
import { Button } from "@/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"

/** A bot of the user's, which they make themselves and pair with by a link. */
export function Telegram({ agent, platform, pair }: Of & { pair: boolean }) {
  if (platform.account)
    return <Connected agent={agent} platform={platform} account={platform.account} pair={pair} />
  return (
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
  )
}

export const telegramTroubles: Troubles = {
  [Problem.IM_PROBLEM_REFUSED]: { word: m.im_refused, text: m.telegram_refused_text },
  [Problem.IM_PROBLEM_ELSEWHERE]: { word: m.im_elsewhere, text: m.telegram_elsewhere_text },
  [Problem.IM_PROBLEM_DIVERTED]: { word: m.im_diverted, text: m.telegram_diverted_text },
  [Problem.IM_PROBLEM_AWAY]: { word: m.im_away, text: m.telegram_away_text },
}

function Connected({ agent, platform, account, pair }: Of & { account: IMAccount; pair: boolean }) {
  const [open, setOpen] = useState<"token" | "disconnect">()
  const { pairedAt } = account
  const close = () => setOpen(undefined)
  return (
    <>
      <Entry
        title={called(account)}
        text={<State of={account} platform={platform.name} troubles={telegramTroubles} />}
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
        <Stuck of={account} troubles={telegramTroubles} />
        <Misnamed agent={agent} platform={platform} of={account} />
        <OtherAvatar agent={agent} platform={platform} of={account} />
        {open === "token" && <Token agent={agent} platform={platform} close={close} />}
        {open === "disconnect" && (
          <Disconnect agent={agent} platform={platform} close={close}>
            <p className="ui text-pretty">{m.telegram_disconnect_text()}</p>
          </Disconnect>
        )}
      </Entry>
      {/* A link that was opened is of no use any more. */}
      <Pairing
        key={pairedAt ? timestampMs(pairedAt) : ""}
        agent={agent}
        platform={platform}
        account={account}
        wanted={pair}
      />
    </>
  )
}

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

/** Who the user is there. The core shows it once the link was opened. */
function Pairing({
  agent,
  platform: { id, name },
  account: { peer, pairedAt },
  wanted,
}: Of & { account: IMAccount; wanted: boolean }) {
  const at = { agentId: agent.id, platform: id }
  const link = useAct(() => api.createIMLink(at))
  const unpair = useAct(() => api.unpairIM(at))
  const [asked, setAsked] = useState(false)
  // Whoever comes here to pair has asked for the link already. The address forgets it, or
  // the page would make another one each time it is loaded.
  const navigate = useNavigate()
  const { mutate } = link
  const makes = wanted && !peer
  useEffect(() => {
    if (!makes) return
    mutate(undefined)
    void navigate({ to: ".", search: {}, replace: true })
  }, [makes, mutate, navigate])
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
  if (peer && asked)
    return (
      <Asking
        text={m.im_unpair_ask({ name: agent.name, platform: name })}
        why={unpair.error && <Why reason={{ text: refusal(unpair.error, name) }} />}
        yes={m.im_unpair()}
        no={m.provider_keep()}
        busy={unpair.isPending}
        act={() => unpair.mutate(undefined)}
        close={() => setAsked(false)}
      />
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
              onClick={() => {
                unpair.reset()
                setAsked(true)
              }}
            >
              {m.im_unpair()}
            </Button>
          </>
        ) : (
          !link.data && make(m.im_link(), "default")
        )
      }
    >
      {link.error && <Why reason={{ text: refusal(link.error, name) }} />}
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
        <p className="remark text-pretty text-muted-foreground">{m.im_link_until({ peer })}</p>
      )}
    </>
  )
}
