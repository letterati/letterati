import { Seal } from "@letterati/react"
import { useMutation } from "@tanstack/react-query"
import { cn } from "cn"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { setHue } from "@/lib/agents"
import { Why } from "@/models"
import { lineOf } from "@/page"
import { m } from "@/paraglide/messages"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** Those an agent is told of by name as well. Red is not among them: it is kept for what
 * waits for a person. */
const hues: [hue: number, name: () => string][] = [
  [60, m.hue_orange],
  [90, m.hue_yellow],
  [130, m.hue_grass],
  [160, m.hue_emerald],
  [200, m.hue_cyan],
  [250, m.hue_blue],
  [290, m.hue_violet],
  [330, m.hue_magenta],
  [350, m.hue_rose],
]

/** The colour of an agent, which counts at once. It may have chosen one between these. */
export function Hue({ agent }: { agent: Agent }) {
  const save = useMutation({ mutationFn: (hue?: number) => setHue(agent.id, hue) })
  const now = save.isPending ? save.variables : agent.hue
  const all: [hue: number | undefined, name: string][] = hues.map(([hue, name]) => [hue, name()])
  if (agent.hue !== undefined && !hues.some(([hue]) => hue === agent.hue)) {
    const own = agent.hue
    const at = hues.findIndex(([hue]) => hue > own)
    all.splice(at < 0 ? all.length : at, 0, [own, m.hue_other({ hue: own })])
  }
  all.unshift([undefined, m.hue_none()])
  return (
    <div className="border-t">
      <div className={lineOf}>
        {m.agent_hue()}
        <ToggleGroup
          aria-label={m.agent_hue()}
          spacing={0}
          className="flex-wrap max-md:-mx-2"
          value={[String(now)]}
          // Pressing the chosen one again would leave none.
          onValueChange={([next]) =>
            next && !save.isPending && save.mutate(next === "undefined" ? undefined : Number(next))
          }
        >
          {all.map(([hue, name]) => (
            <ToggleGroupItem
              key={String(hue)}
              value={String(hue)}
              aria-label={name}
              title={name}
              className="h-9 min-w-0 px-1 aria-pressed:bg-transparent max-md:h-11 max-md:px-1.5"
            >
              <Seal
                name={agent.name}
                hue={hue}
                size={26}
                filled={hue === now}
                className={cn(hue !== now && "opacity-80")}
              />
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      </div>
      {save.error && (
        <div className="px-4.5 pb-3.5">
          <Why reason={{ text: m.models_failed() }} />
        </div>
      )}
    </div>
  )
}
