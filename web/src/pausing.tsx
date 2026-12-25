import { Code, ConnectError } from "@connectrpc/connect"
import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useMutation } from "@tanstack/react-query"
import { Link, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { type SubmitEvent, useId, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { isParted, meet, pause, resume, sayGoodbye, standingOf } from "@/lib/agents"
import { zone } from "@/lib/talk"
import { when } from "@/lib/when"
import { Actions, Why } from "@/models"
import { Card, lineOf, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { Button, buttonVariants } from "@/ui/button"
import { Field, FieldLabel } from "@/ui/field"
import { Textarea } from "@/ui/textarea"

const marks = {
  here: undefined,
  paused: m.agent_paused,
  leaving: m.agent_leaving,
  parted: m.agent_parted,
}

/** Says beside the name of an agent that is not here why it is not. */
export function Away({ agent }: { agent: Agent }) {
  const mark = marks[standingOf(agent)]
  return mark && <span className="caption shrink-0 text-muted-foreground">{mark()}</span>
}

/** Since when an agent is paused or the user has parted from it, in words. */
export function since(agent: Agent) {
  const of = { name: agent.name, time: when(timestampMs(agent.dormantSince!)) }
  return isParted(agent) ? m.agent_parted_since(of) : m.agent_paused_since(of)
}

/** Has an agent that is paused go on, or meets one again. That leads to the
 * conversation, where it speaks first. */
export function Return({ agent }: { agent: Agent }) {
  const { id: agentId } = agent
  const parted = isParted(agent)
  const navigate = useNavigate()
  // This is gone before the core has answered, so what comes after is a part of it.
  const again = useMutation({
    mutationFn: async () => {
      if (!parted) return resume(agentId)
      await meet(agentId)
      await navigate({ to: "/agents/$agentId", params: { agentId } })
    },
  })
  return (
    <>
      {again.error && <Why reason={{ text: m.models_failed() }} />}
      <Button
        variant="outline"
        className="max-md:h-11"
        disabled={again.isPending}
        onClick={() => again.mutate()}
      >
        {parted ? m.agent_meet() : m.agent_resume()}
      </Button>
    </>
  )
}

/** The way back to an agent the user has parted from, on the side where they find
 * it. */
export const Gone = ({ agent }: { agent: Agent }) => (
  <Card>
    <div className={cn(lineOf, "py-3")}>
      <p className="min-w-60 flex-1 text-pretty wrap-anywhere">{since(agent)}</p>
      <Actions>
        <Return agent={agent} />
        <Link
          to="/agents/$agentId"
          params={{ agentId: agent.id }}
          className={cn(buttonVariants({ variant: "ghost" }), "max-md:h-11")}
        >
          {m.agent_read()}
        </Link>
      </Actions>
    </div>
  </Card>
)

/** The ways to be without an agent, and back from each. One that is saying
 * goodbye is left to it, and one that is gone cannot be paused. */
export function Leaving({ agent }: { agent: Agent }) {
  const standing = standingOf(agent)
  return (
    <>
      {(standing === "here" || standing === "paused") && <Pausing agent={agent} />}
      <Goodbye agent={agent} />
    </>
  )
}

/** Pauses an agent. Nothing is lost by it, so it is no matter for red; but what
 * the agent is doing ends, and so it is asked once. */
function Pausing({ agent }: { agent: Agent }) {
  const { id, name, dormantSince } = agent
  const [asked, setAsked] = useState(false)
  const leave = useMutation({
    mutationFn: () => pause(id),
    onSuccess: () => setAsked(false),
  })
  return (
    <Part title={dormantSince ? m.agent_paused() : m.agent_pause()}>
      <Card>
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-4.5 py-3.5">
          <p className="ui text-pretty wrap-anywhere">
            {dormantSince
              ? since(agent)
              : asked
                ? m.agent_pause_ask({ name })
                : m.agent_pause_text({ name })}
          </p>
          {leave.error && <Why reason={{ text: m.models_failed() }} />}
          <Actions>
            {dormantSince ? (
              <Return agent={agent} />
            ) : asked ? (
              <>
                <Button
                  className="max-md:h-11"
                  disabled={leave.isPending}
                  onClick={() => leave.mutate()}
                >
                  {m.agent_pause()}
                </Button>
                <Button
                  variant="ghost"
                  className="max-md:h-11"
                  disabled={leave.isPending}
                  onClick={() => setAsked(false)}
                >
                  {m.agent_pause_not()}
                </Button>
              </>
            ) : (
              <Button variant="outline" className="max-md:h-11" onClick={() => setAsked(true)}>
                {m.agent_pause()}
              </Button>
            )}
          </Actions>
        </div>
      </Card>
    </Part>
  )
}

/** Says goodbye to an agent. The two can always meet again, which is said before
 * it is done, so that this is no matter for red either. */
function Goodbye({ agent }: { agent: Agent }) {
  const [open, setOpen] = useState(false)
  const { name } = agent
  const standing = standingOf(agent)
  const gone = standing === "leaving" || standing === "parted"
  const title = {
    here: m.agent_goodbye,
    paused: m.agent_goodbye,
    leaving: m.agent_leaving,
    parted: m.agent_parted,
  }[standing]
  return (
    <Part title={title()}>
      <Card>
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-4.5 py-3.5">
          {open && !gone ? (
            <Words agent={agent} close={() => setOpen(false)} />
          ) : (
            <>
              <p className="ui text-pretty wrap-anywhere">
                {standing === "parted"
                  ? since(agent)
                  : standing === "leaving"
                    ? m.agent_leaving_text({ name })
                    : m.agent_goodbye_text()}
              </p>
              {standing === "parted" && (
                <Actions>
                  <Return agent={agent} />
                </Actions>
              )}
              {!gone && (
                <Actions>
                  <Button variant="outline" className="max-md:h-11" onClick={() => setOpen(true)}>
                    {m.agent_goodbye()}
                  </Button>
                </Actions>
              )}
            </>
          )}
        </div>
      </Card>
    </Part>
  )
}

/** What the user has to say with it, if anything. */
function Words({ agent, close }: { agent: Agent; close(): void }) {
  const id = useId()
  const { name, dormantSince } = agent
  const [text, setText] = useState("")
  const leave = useMutation({
    mutationFn: () => sayGoodbye({ agentId: agent.id, text, timeZone: zone }),
    onSuccess: close,
  })
  const long = !!leave.error && ConnectError.from(leave.error).code === Code.InvalidArgument

  function submit(event: SubmitEvent) {
    event.preventDefault()
    leave.mutate()
  }

  return (
    <form onSubmit={submit} className="grid grid-cols-[minmax(0,1fr)] gap-3">
      <p className="ui text-pretty wrap-anywhere">
        {dormantSince ? m.agent_goodbye_paused({ name }) : m.agent_goodbye_ask({ name })}
      </p>
      <Field data-invalid={long || undefined}>
        <FieldLabel htmlFor={id}>{m.agent_goodbye_words()}</FieldLabel>
        <Textarea
          id={id}
          value={text}
          aria-invalid={long || undefined}
          onChange={(e) => {
            setText(e.target.value)
            if (leave.error) leave.reset()
          }}
        />
      </Field>
      {leave.error && <Why reason={{ text: long ? m.chat_too_long() : m.models_failed() }} />}
      <Actions>
        <Button type="submit" className="max-md:h-11" disabled={leave.isPending}>
          {m.agent_goodbye()}
        </Button>
        <Button variant="ghost" className="max-md:h-11" disabled={leave.isPending} onClick={close}>
          {m.agent_pause_not()}
        </Button>
      </Actions>
    </form>
  )
}
