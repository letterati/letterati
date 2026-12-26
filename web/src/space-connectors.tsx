import { useState } from "react"

import { useAgents } from "@/lib/agents"
import { vendors } from "@/lib/coding"
import { api, refusal, useAct } from "@/lib/spaces"
import { Why } from "@/models"
import { Options } from "@/options"
import { Card, Line, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { Connectors, GrantMode, type Space } from "@rpc/letterati/v1/spaces_pb"
import { Ask } from "@/space-settings"

const { CONFIG, ON, OFF } = Connectors

/** Whether the coding agents have there what is connected to their accounts. The other
 * vendors have nothing of the kind. */
export const ConnectorsPart = ({ space }: { space: Space }) => (
  <Part title={m.connectors_title()}>
    <p className="ui text-pretty text-muted-foreground">{m.connectors_text()}</p>
    <Card>
      <Vendor space={space} vendor="codex" value={space.codexConnectors} />
      <Vendor space={space} vendor="claude" value={space.claudeConnectors} />
    </Card>
  </Part>
)

function Vendor({
  space: { id: spaceId, grants },
  vendor,
  value,
}: {
  space: Space
  vendor: "codex" | "claude"
  value: Connectors
}) {
  const agents = useAgents()
  const [asked, setAsked] = useState<Connectors>()
  const set = useAct((connectors: Connectors) => api.setConnectors({ spaceId, vendor, connectors }))
  const { name } = vendors[vendor]!
  // Where an agent is alone, nobody is asked before one is used.
  const alone = grants.find((g) => g.mode === GrantMode.EXCLUSIVE)
  const agent = agents?.find((a) => a.id === alone?.agentId)
  return (
    <>
      <Line label={name}>
        <Options
          label={name}
          value={String(set.isPending ? set.variables : value)}
          options={[
            [String(CONFIG), m.connectors_config()],
            [String(ON), m.connectors_on()],
            [String(OFF), m.connectors_off()],
          ]}
          onChange={(next) => {
            const to: Connectors = Number(next)
            if (alone && value === OFF) setAsked(to)
            else set.mutate(to)
          }}
        />
        {set.error && <Why reason={refusal(set.error)} />}
      </Line>
      {asked !== undefined && (
        <Ask
          text={m.connectors_ask({ name, agent: agent?.name ?? "" })}
          act={() =>
            api
              .setConnectors({ spaceId, vendor, connectors: asked })
              .then(() => setAsked(undefined))
          }
          yes={m.connectors_allow({ name })}
          no={m.space_leave()}
          close={() => setAsked(undefined)}
        />
      )}
    </>
  )
}
