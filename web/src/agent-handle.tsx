import { Code, ConnectError } from "@connectrpc/connect"
import { useMutation } from "@tanstack/react-query"
import { type SubmitEvent, useId, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { setHandle } from "@/lib/agents"
import { Why } from "@/models"
import { Card } from "@/page"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import { Field, FieldLabel } from "@/ui/field"
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/ui/input-group"

/** As the core counts it. */
const longest = 32

const reasons: Partial<Record<Code, () => string>> = {
  [Code.InvalidArgument]: m.agent_handle_wrong,
  [Code.OutOfRange]: m.agent_handle_reserved,
  [Code.AlreadyExists]: m.agent_taken,
}

/** What an agent can be called by besides its name. It is not a part of who the agent
 * is: only the user changes it, and there are no versions of it. */
export function HandlePart({ agent }: { agent: Agent }) {
  const [written, setWritten] = useState<string>()
  const handle = (written ?? agent.handle).trim()
  const save = useMutation({
    mutationFn: () => setHandle(agent.id, handle),
    onSuccess: () => setWritten(undefined),
  })
  const id = useId()

  function submit(event: SubmitEvent) {
    event.preventDefault()
    save.mutate()
  }

  return (
    <Card>
      <form onSubmit={submit} className="grid gap-3 px-4.5 py-4.5">
        <div className="flex items-end gap-2">
          <Field className="min-w-0 flex-1">
            <FieldLabel htmlFor={id}>{m.agent_handle()}</FieldLabel>
            <InputGroup className="max-md:h-11">
              <InputGroupAddon>@</InputGroupAddon>
              <InputGroupInput
                id={id}
                value={written ?? agent.handle}
                maxLength={longest}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                aria-invalid={!!save.error}
                className="max-md:h-11"
                onChange={(e) => {
                  setWritten(e.target.value.toLowerCase().replace(/^[@＠]/, ""))
                  save.reset()
                }}
              />
            </InputGroup>
          </Field>
          <Button
            type="submit"
            className="max-md:h-11"
            disabled={save.isPending || handle === agent.handle}
          >
            {m.space_save()}
          </Button>
        </div>
        {save.error && (
          <Why
            reason={{
              text: (reasons[ConnectError.from(save.error).code] ?? m.models_failed)(),
            }}
          />
        )}
      </form>
    </Card>
  )
}
