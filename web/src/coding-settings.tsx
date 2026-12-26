import { Radio } from "@base-ui/react/radio"
import { RadioGroup } from "@base-ui/react/radio-group"
import { Check } from "lucide-react"
import { useId } from "react"

import { Menu } from "@/coding-menu"
import { Models } from "@/coding-models"
import { choices, chose, nameOf, type Settings } from "@/lib/coding"
import { type Offer, providerName, unlisted } from "@/lib/coding-models"
import { plain } from "@/lib/plain"
import { m } from "@/paraglide/messages"
import { CodingVendor } from "@rpc/letterati/v1/coding_agents_pb"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** What of an offer applies with some settings, and what else there is. */
function useModel(vendor: CodingVendor, settings: Settings, offer?: Offer) {
  const known = offer?.models ?? []
  const recent = choices.use().models[nameOf(vendor)] ?? []
  const usual = offer?.model ?? ""
  // Nobody has to know that a machine has a configuration: what is in it is
  // simply what is chosen already.
  const model = settings.model || usual
  const now = known.find((o) => o.id === model)
  const efforts = now?.efforts ?? []
  const usualEffort = offer?.effort ?? ""
  return {
    // What was chosen elsewhere may be gone here, and is still what applies.
    models: model && !now ? [unlisted(model), ...known] : known,
    recent: recent.map((o) => o.id),
    model,
    usual,
    now,
    // Who bills for it matters where the same one is reached through several.
    twice: !!now?.provider && known.some((o) => o !== now && o.name === now.name),
    efforts,
    usualEffort,
    effort: settings.effort || (!now || efforts.includes(usualEffort) ? usualEffort : ""),
  }
}

interface Choosing {
  vendor: CodingVendor
  settings: Settings
  choose(settings: Settings): void
  /** What there is to choose from, as far as that is known. */
  offer?: Offer
}

/** The model, and how hard it is to think. */
export function ModelChoice({
  vendor,
  settings,
  choose,
  offer,
  open = false,
}: Choosing & {
  /** It stands on a page, and not in something that was opened for it. */
  open?: boolean
}) {
  const all = useModel(vendor, settings, offer)
  const { models, recent, model, usual, now, efforts, usualEffort, effort } = all
  const title = useId()
  return (
    <>
      <Models
        models={models}
        recent={recent}
        chosen={model}
        usual={usual}
        listed={!!now || !offer?.models.length}
        open={open}
        choose={(next) => {
          chose(nameOf(vendor), next)
          choose({
            ...settings,
            // What is configured goes on to apply when that is changed.
            model: next.id === usual ? "" : next.id,
            effort: next.efforts.includes(settings.effort) ? settings.effort : "",
          })
        }}
      />
      {efforts.length > 0 && (
        <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1.5 border-t px-3 py-2">
          <span id={title} className="label shrink-0 text-muted-foreground">
            {m.coding_effort()}
          </span>
          <ToggleGroup
            aria-labelledby={title}
            variant="outline"
            size="sm"
            spacing={0}
            className="flex-auto"
            value={[effort]}
            // Pressing the chosen one again would leave none.
            onValueChange={([next]) =>
              next && choose({ ...settings, effort: next === usualEffort ? "" : next })
            }
          >
            {efforts.map((id) => (
              <ToggleGroupItem
                key={id}
                value={id}
                className="min-w-0 flex-auto max-md:h-11 pointer-coarse:h-11"
              >
                {plain(id)}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
        </div>
      )}
    </>
  )
}

/** What a coding agent is going to work with, at the foot of the box one begins a
 * room in: the model, and whether it asks first. Each says what applies now, and
 * opens to change it. */
export function SettingsLine({
  notFree,
  user,
  ...choosing
}: Choosing & {
  /** Why it has to ask on that machine. */
  notFree?: string
  /** Whose permissions it has on the machine. */
  user?: string
}) {
  const { vendor, settings, choose, offer } = choosing
  const { now, model, twice, effort } = useModel(vendor, settings, offer)
  const { free } = settings
  return (
    // The name gives way before any of it goes to another line.
    <div className="flex min-w-44 flex-1">
      <Menu
        below={225}
        className="w-96"
        label={m.coding_model()}
        gives
        shows={
          <>
            <span className="truncate">{plain(now?.name || model) || m.coding_model_usual()}</span>
            {now && twice && (
              <span className="truncate text-muted-foreground max-md:hidden">
                {providerName(now.provider)}
              </span>
            )}
            {effort && (
              <span className="shrink-0 text-muted-foreground max-md:hidden">{plain(effort)}</span>
            )}
          </>
        }
      >
        <ModelChoice {...choosing} />
      </Menu>
      <Menu
        below={230}
        label={m.coding_asking()}
        shows={<span>{free ? m.coding_free() : m.coding_asks_first()}</span>}
      >
        <Asking
          vendor={vendor}
          free={free}
          notFree={notFree}
          user={user}
          choose={(to) => choose({ ...settings, free: to })}
        />
      </Menu>
    </div>
  )
}

/** Whether it asks first. Both say what they mean, so that nobody has to turn
 * one on to find out what the other was. */
export function Asking({
  vendor,
  free,
  fixed = false,
  notFree,
  user,
  choose,
}: {
  vendor: CodingVendor
  free: boolean
  /** It is only to be read. */
  fixed?: boolean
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
        : fixed
          ? m.coding_free_not_there()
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
        className="grid min-h-0 overflow-y-auto py-1"
      >
        {all.map(({ value, title, text }) => (
          <Radio.Root
            key={title}
            value={value}
            aria-label={title}
            aria-describedby={`${id}-${value}`}
            // One can always take it back.
            disabled={value && (fixed || !!notFree) && !free}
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
