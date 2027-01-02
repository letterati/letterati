import { Radio } from "@base-ui/react/radio"
import { RadioGroup } from "@base-ui/react/radio-group"
import { cn } from "cn"
import { Check } from "lucide-react"
import { type ComponentProps, type ReactNode, useId } from "react"

import { Menu } from "@/coding-menu"
import { Models } from "@/coding-models"
import { choices, chose, nameOf, type Settings } from "@/lib/coding"
import { type Offer, providerName, unlisted } from "@/lib/coding-models"
import { locale } from "@/lib/look"
import { plain } from "@/lib/plain"
import { Outside } from "@/models"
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
function ModelChoice({ vendor, settings, choose, offer }: Choosing) {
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

/** Where a menu stands. */
type Standing = Pick<ComponentProps<typeof Menu>, "below" | "align">

/** Says which model applies, and opens to change it. */
export function ModelMenu({
  below,
  align,
  whole = false,
  children,
  ...choosing
}: Choosing &
  Standing & {
    /** There is room for all it says on a phone, too. */
    whole?: boolean
    /** What there is to say below them. */
    children?: ReactNode
  }) {
  const { now, model, twice, effort } = useModel(choosing.vendor, choosing.settings, choosing.offer)
  return (
    <Menu
      below={below}
      align={align}
      className="w-96"
      label={m.coding_model()}
      gives
      shows={
        <>
          <span className="truncate">{plain(now?.name || model) || m.coding_model_usual()}</span>
          {now && twice && (
            <span className={cn("truncate text-muted-foreground", !whole && "max-md:hidden")}>
              {providerName(now.provider)}
            </span>
          )}
          {effort && (
            <span className={cn("shrink-0 text-muted-foreground", !whole && "max-md:hidden")}>
              {plain(effort)}
            </span>
          )}
        </>
      }
    >
      <ModelChoice {...choosing} />
      {children}
    </Menu>
  )
}

/** Says whether it asks first, and opens to change it. */
export const AskingMenu = ({
  below,
  align,
  warns = false,
  children,
  ...asking
}: ComponentProps<typeof Asking> &
  Standing & {
    /** What there is to say below them. */
    children?: ReactNode
    /** That it asks nobody is to be seen from afar. */
    warns?: boolean
  }) => (
  <Menu
    below={below}
    align={align}
    label={m.coding_asking()}
    shows={
      <span className={cn(warns && asking.free && "text-caution")}>
        {asking.free ? m.coding_free() : m.coding_asks_first()}
      </span>
    }
  >
    <Asking {...asking} />
    {children}
  </Menu>
)

/** What a coding agent is going to work with, at the foot of the box one begins a
 * room in: the model, and whether it asks first. */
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
  const { vendor, settings, choose } = choosing
  return (
    // The name gives way before any of it goes to another line.
    <div className="flex min-w-44 flex-1">
      <ModelMenu below={225} {...choosing} />
      <AskingMenu
        below={230}
        vendor={vendor}
        free={settings.free}
        notFree={notFree}
        user={user}
        choose={(free) => choose({ ...settings, free })}
      />
    </div>
  )
}

/** What the vendors say of what is connected to an account with them. The others have
 * nothing of the kind. */
const connectorsPage = (vendor: CodingVendor) => {
  const chinese = locale.get() === "zh-Hans"
  switch (vendor) {
    case CodingVendor.CODEX:
      return `https://help.openai.com/${chinese ? "zh-hans-cn" : "en"}/articles/11487775`
    case CodingVendor.CLAUDE:
      return `https://support.claude.com/${chinese ? "zh-CN" : "en"}/articles/11176164`
  }
}

/** Whether it asks first. Both say what they mean, so that nobody has to turn
 * one on to find out what the other was. */
function Asking({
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
  // What is connected to an account is not on that machine: whoever lets one work
  // without asking has to know that it is meant, too.
  const connectors = connectorsPage(vendor)
  const everything = connectors
    ? { of: m.coding_free_text_connected, somebody: m.coding_free_text_connected_somebody }
    : { of: m.coding_free_text, somebody: m.coding_free_text_somebody }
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
            ? everything.of({ user })
            : everything.somebody(),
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
                className="remark text-pretty wrap-anywhere text-muted-foreground"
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
        <p className="remark shrink-0 border-t px-3 py-2 text-pretty text-muted-foreground">
          {m.coding_pi_no_sandbox()}
        </p>
      )}
      {connectors && (
        // Not within the choice, which a click on it would make.
        <p className="shrink-0 border-t px-3 py-2">
          <Outside href={connectors}>{m.coding_connectors_about()}</Outside>
        </p>
      )}
    </>
  )
}
