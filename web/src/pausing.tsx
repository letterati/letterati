import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useMutation } from "@tanstack/react-query"
import { useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { pause, resume } from "@/lib/agents"
import { when } from "@/lib/when"
import { Actions, Why } from "@/models"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

/** Since when an agent is paused, in words. */
export const since = ({ name, dormantSince }: Agent) =>
  m.agent_paused_since({ name, time: when(timestampMs(dormantSince!)) })

/** Has an agent that is paused go on. */
export function Resume({ agent }: { agent: Agent }) {
  const again = useMutation({ mutationFn: () => resume(agent.id) })
  return (
    <>
      {again.error && <Why reason={{ text: m.models_failed() }} />}
      <Button
        variant="outline"
        className="max-md:h-11"
        disabled={again.isPending}
        onClick={() => again.mutate()}
      >
        {m.agent_resume()}
      </Button>
    </>
  )
}

/** Pauses an agent. Nothing is lost by it, so it is no matter for
 * red; but what the agent is doing ends, and so it is asked once. */
export function Pausing({ agent }: { agent: Agent }) {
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
              <Resume agent={agent} />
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
