import { useId } from "react"

import { api, refusal, useAct } from "@/lib/im"
import { Lark } from "@/messaging-lark"
import type { Of } from "@/messaging-parts"
import { Telegram } from "@/messaging-telegram"
import { Why } from "@/models"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { ListIMPlatformsResponse } from "@rpc/letterati/v1/im_pb"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** What an agent has on a messaging platform, and what can be done about it. */
export const PlatformPart = ({ agent, platform }: Of) => (
  <Part title={platform.name}>
    <Card>
      {platform.id === "lark" ? (
        <Lark agent={agent} platform={platform} />
      ) : (
        <Telegram agent={agent} platform={platform} />
      )}
    </Card>
  </Part>
)

const last = "last"

/** Where an agent writes of its own accord. There is nothing to choose while the
 * user is on one platform only, unless they chose another before. */
export function WherePart({
  agent: { id: agentId, name },
  all: { platforms, chosen },
}: {
  agent: Agent
  all: ListIMPlatformsResponse
}) {
  const label = useId()
  const choose = useAct((platform: string) => api.chooseIMPlatform({ agentId, platform }))
  const paired = platforms.filter((one) => one.account?.peer)
  const lost = !!chosen && !paired.some((one) => one.id === chosen)
  if (paired.length < 2 && !lost) return null
  const nameOf = (id: string) => platforms.find((one) => one.id === id)?.name ?? id
  return (
    <Part title={m.im_where()}>
      <Card>
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-4.5 py-3.5">
          <p id={label} className="ui text-pretty">
            {m.im_where_text({ name })}
          </p>
          <ToggleGroup
            aria-labelledby={label}
            variant="outline"
            className="flex-wrap"
            // What does not count now is not shown as if it did.
            value={lost ? [] : [chosen || last]}
            // Pressing the chosen one again would leave none.
            onValueChange={([next]) => next && choose.mutate(next === last ? "" : next)}
          >
            {[{ id: last, name: m.im_where_last() }, ...paired].map((one) => (
              <ToggleGroupItem key={one.id} value={one.id} className="max-md:h-11">
                {one.name}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
          {lost && (
            <output className="ui text-pretty text-caution">
              {m.im_where_lost({ name, platform: nameOf(chosen) })}
            </output>
          )}
          {choose.error && <Why reason={{ text: refusal(choose.error, nameOf(chosen)) }} />}
        </div>
      </Card>
    </Part>
  )
}
