import { Seal } from "@letterati/react"
import { useMutation } from "@tanstack/react-query"
import { cn } from "cn"
import { type CSSProperties, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { isShown, setHue, useAgents } from "@/lib/agents"
import { vendors } from "@/lib/coding"
import { portraitOf } from "@/lib/portrait"
import { Why } from "@/models"
import { lineOf } from "@/page"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

const last = 359

/** Where the thumb stands while there is no colour: somewhere, and in ink. */
const nowhere = 250

/** The colour of an agent: any hue there is, on a bar under which the others stand where
 * theirs is, so that one sees which is too near. It counts once it is saved, since the agent
 * is told of each change. */
export function Hue({ agent }: { agent: Agent }) {
  const [draft, setDraft] = useState<number>()
  const save = useMutation({
    mutationFn: (hue?: number) => setHue(agent.id, hue),
    onSuccess: () => setDraft(undefined),
  })
  const others = [
    ...(useAgents() ?? []).filter((a) => a.id !== agent.id && isShown(a)),
    ...Object.values(vendors),
  ].flatMap((who) => (who.hue === undefined ? [] : [{ who, at: who.hue }]))
  const hue = draft ?? agent.hue
  return (
    <fieldset aria-label={m.agent_hue()} className="min-w-0 border-t pb-3.5">
      <div className={lineOf}>
        <span className="flex items-center gap-2.5">
          <Seal {...portraitOf({ ...agent, hue })} size={28} />
          {m.agent_hue()}
        </span>
        {draft !== undefined ? (
          <span className="flex gap-2">
            <Button
              variant="ghost"
              className="max-md:h-11"
              disabled={save.isPending}
              onClick={() => {
                setDraft(undefined)
                save.reset()
              }}
            >
              {m.hue_leave()}
            </Button>
            <Button
              className="max-md:h-11"
              disabled={save.isPending || draft === agent.hue}
              onClick={() => save.mutate(draft)}
            >
              {m.space_save()}
            </Button>
          </span>
        ) : (
          agent.hue !== undefined && (
            <Button
              variant="ghost"
              className="max-md:h-11"
              disabled={save.isPending}
              onClick={() => save.mutate(undefined)}
            >
              {m.hue_clear()}
            </Button>
          )
        )}
      </div>
      {/* The thumb is 20px wide and its middle is where the hue is, so that it stands over
          the ends by half of that. */}
      <div className="relative mx-2">
        <span className="absolute inset-x-2.5 top-3 h-2 rounded-full bg-(image:--lt-party-hues) pointer-coarse:top-4.5" />
        <input
          type="range"
          aria-label={m.agent_hue()}
          aria-valuetext={hue === undefined ? m.hue_none() : undefined}
          min={0}
          max={last}
          value={hue ?? nowhere}
          disabled={save.isPending}
          style={{ "--lt-hue": hue } as CSSProperties}
          className={cn(
            "relative block h-8 w-full cursor-pointer appearance-none bg-transparent outline-none pointer-coarse:h-11",
            hue === undefined ? "[--thumb:var(--lt-ink)]" : "party [--thumb:var(--lt-party-ink)]",
            "[&::-webkit-slider-thumb]:size-5 [&::-webkit-slider-thumb]:appearance-none [&::-webkit-slider-thumb]:rounded-full [&::-webkit-slider-thumb]:border-3 [&::-webkit-slider-thumb]:border-card [&::-webkit-slider-thumb]:bg-(--thumb) [&::-webkit-slider-thumb]:ring-1 [&::-webkit-slider-thumb]:ring-input focus-visible:[&::-webkit-slider-thumb]:ring-2 focus-visible:[&::-webkit-slider-thumb]:ring-ring",
            "[&::-moz-range-thumb]:box-border [&::-moz-range-thumb]:size-5 [&::-moz-range-thumb]:rounded-full [&::-moz-range-thumb]:border-3 [&::-moz-range-thumb]:border-card [&::-moz-range-thumb]:bg-(--thumb) [&::-moz-range-thumb]:ring-1 [&::-moz-range-thumb]:ring-input focus-visible:[&::-moz-range-thumb]:ring-2 focus-visible:[&::-moz-range-thumb]:ring-ring",
          )}
          onChange={({ target }) => {
            save.reset()
            setDraft(target.valueAsNumber)
          }}
        />
        <div aria-hidden className="relative mx-2.5 h-5">
          {others.map(({ who, at }) => (
            <span
              key={who.id}
              title={who.name}
              className="absolute flex -translate-x-1/2"
              style={{ left: `${(at / last) * 100}%` }}
            >
              <Seal {...portraitOf(who)} size={20} />
            </span>
          ))}
        </div>
      </div>
      {save.error && (
        <div className="px-4.5 pt-3">
          <Why reason={{ text: m.models_failed() }} />
        </div>
      )}
    </fieldset>
  )
}
