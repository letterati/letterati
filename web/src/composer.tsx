import { Composer as Box } from "@letterati/react"
import { type RefObject, useEffect, useRef, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { touch } from "@/lib/look"
import { say, words } from "@/lib/talk"
import { m } from "@/paraglide/messages"

/** Where one writes to an agent. The words stay in this browser until they
 * are sent, whichever page they were begun on. */
export function Composer({
  agent,
  placeholder,
  from,
}: {
  agent: Agent
  placeholder: string
  /** The portrait whose light runs down to the box. */
  from?: RefObject<HTMLElement | null>
}) {
  const field = useRef<HTMLTextAreaElement>(null)
  const text = words.use()
  const [long, setLong] = useState(false)
  useEffect(() => {
    if (!touch) field.current?.focus({ preventScroll: true })
  }, [])
  return (
    <div className="w-full [&_textarea]:min-h-7!">
      {long && (
        <p role="alert" className="ui pb-2 text-stuck">
          {m.chat_too_long()}
        </p>
      )}
      <Box
        fieldRef={field}
        from={from}
        to={agent.name}
        hideTo
        hue={agent.hue}
        working={!!agent.workingSince}
        value={text}
        onChange={(next) => {
          words.set(next)
          setLong(false)
        }}
        onSend={(next) => {
          if (say(agent.mainConversationId, next)) words.set("")
          else setLong(true)
        }}
        enterSends
        placeholder={placeholder}
      />
    </div>
  )
}
