import { cn } from "cn"
import { ChevronDown } from "lucide-react"
import { useState } from "react"

import { useAgents } from "@/lib/agents"
import { vendors } from "@/lib/coding"
import { api, refusal, useAct } from "@/lib/spaces"
import { Why } from "@/models"
import { Options } from "@/options"
import { Line, lineOf, pressable } from "@/page"
import { m } from "@/paraglide/messages"
import { Connectors as Setting, GrantMode, type Space } from "@rpc/letterati/v1/spaces_pb"
import { Ask } from "@/space-settings"

const { CONFIG, ON, OFF } = Setting

/** Whether the coding agents have there what is connected to their accounts. The other
 * vendors have nothing of the kind. */
export function Connectors({ space }: { space: Space }) {
  const [open, setOpen] = useState(false)
  const all = [
    ["codex", space.codexConnectors],
    ["claude", space.claudeConnectors],
  ] as const
  return (
    <section aria-label={m.connectors_title()} className="grid grid-cols-[minmax(0,1fr)]">
      <button
        type="button"
        aria-expanded={open}
        className={cn(lineOf, pressable, "w-full flex-nowrap text-left")}
        onClick={() => setOpen(!open)}
      >
        <span className="shrink-0">{m.connectors_title()}</span>
        <span className="flex min-w-0 items-center gap-2 text-muted-foreground">
          <span className="caption truncate">
            {all
              .map(([vendor, is]) => `${vendors[vendor]!.name} ${wordOf[is]()}`)
              .join(m.list_separator())}
          </span>
          <ChevronDown className={cn("size-4 shrink-0", open && "rotate-180")} />
        </span>
      </button>
      {open && (
        <div className="border-t">
          <p className="remark px-4.5 py-3 text-pretty text-muted-foreground">
            {m.connectors_text()}
          </p>
          {all.map(([vendor, is]) => (
            <Vendor key={vendor} space={space} vendor={vendor} value={is} />
          ))}
        </div>
      )}
    </section>
  )
}

const wordOf = {
  [Setting.UNSPECIFIED]: m.connectors_config,
  [CONFIG]: m.connectors_config,
  [ON]: m.connectors_on,
  [OFF]: m.connectors_off,
}

function Vendor({
  space: { id: spaceId, grants },
  vendor,
  value,
}: {
  space: Space
  vendor: "codex" | "claude"
  value: Setting
}) {
  const agents = useAgents()
  const [asked, setAsked] = useState<Setting>()
  const set = useAct((connectors: Setting) => api.setConnectors({ spaceId, vendor, connectors }))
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
            const to: Setting = Number(next)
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
