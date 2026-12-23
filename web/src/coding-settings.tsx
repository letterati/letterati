import { Popover } from "@base-ui/react/popover"
import { Switch } from "@letterati/react"
import { SlidersHorizontal } from "lucide-react"
import { type ReactNode, useId } from "react"

import type { Settings } from "@/lib/coding"
import { plain } from "@/lib/plain"
import { m } from "@/paraglide/messages"
import type { CodingStanding } from "@rpc/letterati/v1/coding_agents_pb"
import { Button } from "@/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** Stands for what the machine's configuration says; no model is called so. */
const configured = "\u0000"

/** What a coding agent works with, in a line at the box one writes in, which
 * opens to change it. */
export function SettingsLine({
  settings,
  choose,
  standing,
  user,
  onOpen,
  children,
}: {
  settings: Settings
  choose(settings: Settings): void
  /** What there is to choose from, once that is known. */
  standing?: CodingStanding
  /** As whom it works on the machine, if that is known. */
  user?: string
  onOpen?(): void
  /** What else there is to say about it. */
  children?: ReactNode
}) {
  const { model, effort, free } = settings
  const models = standing?.models ?? []
  const nameOf = (id: string) => models.find((o) => o.id === id)?.name || id
  // What was chosen elsewhere may be gone here, and is still what applies.
  const listed =
    model && !models.some((o) => o.id === model) ? [{ id: model, name: model }, ...models] : models
  const efforts = models.find((o) => o.id === (model || standing?.model))?.efforts ?? []
  const shown = effort && !efforts.includes(effort) ? [effort, ...efforts] : efforts
  const what =
    [model && nameOf(model), effort, free && m.coding_free()].filter(Boolean).join(" · ") ||
    m.coding_configured()
  const notFree = standing?.notFree
  return (
    <Popover.Root onOpenChange={(open) => open && onOpen?.()}>
      <Popover.Trigger
        render={
          <Button
            variant="ghost"
            aria-label={m.coding_settings({ what })}
            className="max-w-full min-w-0 shrink text-muted-foreground max-md:h-11 pointer-coarse:h-11"
          />
        }
      >
        <SlidersHorizontal />
        <span className="truncate">{what}</span>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner side="top" align="start" sideOffset={6} className="z-50">
          <Popover.Popup className="grid max-h-(--available-height) w-88 max-w-[calc(100vw-1.75rem)] grid-cols-[minmax(0,1fr)] gap-4 overflow-y-auto bg-popover p-4 text-popover-foreground shadow-md outline-none">
            <Choice title={m.coding_model()}>
              {(label) => (
                <ToggleGroup
                  aria-labelledby={label}
                  orientation="vertical"
                  spacing={0}
                  className="max-h-60 w-full overflow-y-auto border"
                  value={[model || configured]}
                  // Pressing the chosen one again would leave none.
                  onValueChange={([next]) => {
                    if (next === undefined) return
                    const id = next === configured ? "" : next
                    const can = models.find((o) => o.id === (id || standing?.model))?.efforts
                    choose({ ...settings, model: id, effort: can?.includes(effort) ? effort : "" })
                  }}
                >
                  {[{ id: configured, name: asOf(standing) }, ...listed].map(({ id, name }) => (
                    <ToggleGroupItem
                      key={id}
                      value={id}
                      className="h-auto min-h-8 justify-start px-2.5! py-1.5 text-left max-md:min-h-11"
                    >
                      <span className="min-w-0 wrap-anywhere whitespace-normal">
                        {plain(name || id)}
                      </span>
                    </ToggleGroupItem>
                  ))}
                </ToggleGroup>
              )}
            </Choice>
            {shown.length > 0 && (
              <Choice title={m.coding_effort()}>
                {(label) => (
                  <ToggleGroup
                    aria-labelledby={label}
                    variant="outline"
                    className="w-full flex-wrap"
                    value={[effort || configured]}
                    onValueChange={([next]) =>
                      next !== undefined &&
                      choose({ ...settings, effort: next === configured ? "" : next })
                    }
                  >
                    {[configured, ...shown].map((id) => (
                      <ToggleGroupItem key={id} value={id} className="max-md:h-11">
                        {id === configured ? m.coding_effort_configured() : id}
                      </ToggleGroupItem>
                    ))}
                  </ToggleGroup>
                )}
              </Choice>
            )}
            <Switch
              label={m.coding_free()}
              detail={
                notFree
                  ? m.coding_free_not({ why: plain(notFree) })
                  : user
                    ? m.coding_free_text({ user })
                    : m.coding_free_text_somebody()
              }
              checked={free}
              // One can always take it back.
              disabled={!!notFree && !free}
              onChange={(on) => choose({ ...settings, free: on })}
            />
            {children}
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  )
}

function asOf(standing?: CodingStanding) {
  const named = standing?.models.find((o) => o.id === standing.model)?.name || standing?.model
  const what = [named, standing?.effort].filter(Boolean).join(" · ")
  return what ? m.coding_configured_as({ what }) : m.coding_configured()
}

function Choice({ title, children }: { title: string; children(label: string): ReactNode }) {
  const id = useId()
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-1.5">
      <span id={id} className="label text-muted-foreground">
        {title}
      </span>
      {children(id)}
    </div>
  )
}
