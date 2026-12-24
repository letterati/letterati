import { Radio } from "@base-ui/react/radio"
import { RadioGroup } from "@base-ui/react/radio-group"
import { Check } from "lucide-react"
import { type ReactNode, useId } from "react"

import { Menu } from "@/coding-menu"
import { Models } from "@/coding-models"
import { choices, chose, providerName, type Settings, vendors } from "@/lib/coding"
import { plain } from "@/lib/plain"
import { m } from "@/paraglide/messages"
import { type CodingStanding, CodingVendor } from "@rpc/letterati/v1/coding_agents_pb"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** What a coding agent works with, at the foot of the box one writes in: the
 * model, and whether it asks first. Each says what applies now, and opens to
 * change it. */
export function SettingsLine({
  vendor,
  settings,
  choose,
  standing,
  user,
  below,
  onOpen,
  children,
}: {
  vendor: CodingVendor
  settings: Settings
  choose(settings: Settings): void
  /** What there is to choose from, once that is known. */
  standing?: CodingStanding
  /** Whose permissions it has on the machine. */
  user?: string
  /** What opens is to leave free what stands above. */
  below?: boolean
  onOpen?(): void
  /** What there is to say about changing any of it, below that. */
  children?: ReactNode
}) {
  const { effort, free } = settings
  const known = standing?.models ?? []
  const name = Object.values(vendors).find((v) => v.vendor === vendor)!.id
  const recent = choices.use().models[name] ?? []
  const usual = standing?.model ?? ""
  // Nobody has to know that a machine has a configuration: what is in it is
  // simply what is chosen already.
  const model = settings.model || usual
  // What was chosen elsewhere may be gone here, and is still what applies.
  const models =
    model && !known.some((o) => o.id === model) ? [{ id: model, name: model }, ...known] : known
  const now = known.find((o) => o.id === model)
  // Who bills for it matters where the same one is reached through several.
  const twice = now?.provider && known.some((o) => o !== now && o.name === now.name)
  const efforts = now?.efforts ?? []
  const usualEffort = standing?.effort ?? ""
  const applies = effort || (!now || efforts.includes(usualEffort) ? usualEffort : "")
  const title = useId()

  return (
    <>
      <Menu
        below={below ? 340 : undefined}
        onOpen={onOpen}
        label={m.coding_model()}
        gives
        shows={
          <>
            <span className="truncate">{plain(now?.name || model) || m.coding_model_usual()}</span>
            {twice && (
              <span className="truncate text-muted-foreground max-md:hidden">
                {plain(providerName(now.provider))}
              </span>
            )}
            {applies && (
              <span className="shrink-0 text-muted-foreground max-md:hidden">{plain(applies)}</span>
            )}
          </>
        }
      >
        <Models
          models={models}
          recent={recent}
          chosen={model}
          usual={usual}
          choose={(id) => {
            const can = known.find((o) => o.id === id)?.efforts
            chose(name, id)
            choose({
              ...settings,
              // What is configured goes on to apply when that is changed.
              model: id === usual ? "" : id,
              effort: can?.includes(effort) ? effort : "",
            })
          }}
        />
        {efforts.length > 0 && (
          <div className="grid shrink-0 gap-1.5 border-t px-3 py-2.5">
            <span id={title} className="label text-muted-foreground">
              {m.coding_effort()}
            </span>
            <ToggleGroup
              aria-labelledby={title}
              variant="outline"
              size="sm"
              spacing={0}
              className="w-full"
              value={[applies]}
              // Pressing the chosen one again would leave none.
              onValueChange={([next]) =>
                next && choose({ ...settings, effort: next === usualEffort ? "" : next })
              }
            >
              {efforts.map((id) => (
                <ToggleGroupItem key={id} value={id} className="min-w-0 flex-auto max-md:h-11">
                  {plain(id)}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          </div>
        )}
        {children && <div className="grid shrink-0 gap-1.5 border-t px-3 py-2">{children}</div>}
      </Menu>
      <Menu
        below={below ? 230 : undefined}
        onOpen={onOpen}
        label={m.coding_asking()}
        shows={<span>{free ? m.coding_free() : m.coding_asks_first()}</span>}
      >
        <Asking
          vendor={vendor}
          free={free}
          notFree={standing?.notFree}
          user={user}
          choose={(to) => choose({ ...settings, free: to })}
        />
        {children && <div className="grid shrink-0 gap-1.5 border-t px-3 py-2">{children}</div>}
      </Menu>
    </>
  )
}

/** Whether it asks first. Both say what they mean, so that nobody has to turn
 * one on to find out what the other was. */
function Asking({
  vendor,
  free,
  notFree,
  user,
  choose,
}: {
  vendor: CodingVendor
  free: boolean
  notFree?: string
  user?: string
  choose(free: boolean): void
}) {
  const id = useId()
  const pi = vendor === CodingVendor.PI
  const all = [
    {
      value: false,
      title: m.coding_asks_first(),
      text: pi ? m.coding_pi_asks() : m.coding_asks_first_text(),
    },
    {
      value: true,
      title: m.coding_free(),
      text: notFree
        ? m.coding_free_not({ why: plain(notFree) })
        : user
          ? m.coding_free_text({ user })
          : m.coding_free_text_somebody(),
    },
  ]
  return (
    <>
      <RadioGroup
        aria-label={m.coding_asking()}
        value={free}
        onValueChange={(to) => choose(to)}
        className="grid py-1"
      >
        {all.map(({ value, title, text }) => (
          <Radio.Root
            key={title}
            value={value}
            aria-label={title}
            aria-describedby={`${id}-${value}`}
            // One can always take it back.
            disabled={value && !!notFree && !free}
            className="group flex cursor-default items-start gap-2 px-3 py-2 text-left outline-none hover:bg-accent focus-visible:bg-accent data-disabled:hover:bg-transparent"
          >
            <span className="grid min-w-0 flex-1 gap-0.5">
              <span className="ui group-data-disabled:text-muted-foreground">{title}</span>
              <span
                id={`${id}-${value}`}
                className="caption text-pretty wrap-anywhere text-muted-foreground"
              >
                {text}
              </span>
            </span>
            <span className="mt-0.5 size-4 shrink-0">
              {value === free && <Check className="size-4" />}
            </span>
          </Radio.Root>
        ))}
      </RadioGroup>
      {pi && (
        <p className="caption shrink-0 border-t px-3 py-2 text-pretty text-muted-foreground">
          {m.coding_pi_no_sandbox()}
        </p>
      )}
    </>
  )
}
