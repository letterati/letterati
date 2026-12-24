import { Combobox } from "@base-ui/react/combobox"
import { cn } from "cn"
import { Check, ChevronRight, Search } from "lucide-react"
import { useMemo, useState } from "react"

import { providerName } from "@/lib/coding"
import { touch } from "@/lib/look"
import { plain } from "@/lib/plain"
import { m } from "@/paraglide/messages"
import type { CodingModel } from "@rpc/letterati/v1/coding_agents_pb"
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/ui/input-group"

type Model = Pick<CodingModel, "id" | "name"> & {
  provider?: string
  /** It stands for this many of the provider's, which are shown when it is
   * pressed. */
  folded?: number
}
type Group = { value: string; label?: string; items: Model[] }

/** With fewer one sees them all at once: there is nothing to search or fold. */
const many = 8

/** Whether every word one typed is in it somewhere. */
const fits = ({ id, name, provider = "" }: Model, typed: string) => {
  const all = `${name} ${id} ${providerName(provider)}`.toLowerCase()
  return typed
    .toLowerCase()
    .split(/\s+/)
    .every((word) => all.includes(word))
}

/** The models to choose from: those used lately, and then all, by whom they are
 * reached through. */
export function Models({
  models,
  recent,
  chosen,
  usual,
  choose,
}: {
  models: Model[]
  /** The ids of those chosen lately, the latest first. */
  recent: string[]
  /** The one that applies, empty when that is not known. */
  chosen: string
  /** The one that applies when none is chosen. */
  usual: string
  choose(id: string): void
}) {
  const [typed, setTyped] = useState("")
  const [unfolded, setUnfolded] = useState<string[]>([])
  // Nothing is to move under the finger when one is chosen.
  const [lately] = useState(() => [...new Set([chosen, ...recent])])
  const long = models.length > many
  const words = typed.trim()

  const groups = useMemo<Group[]>(() => {
    const found = words ? models.filter((o) => fits(o, words)) : models
    // Those with few come first: behind one with hundreds nobody finds them.
    const by = [...Map.groupBy(found, (o) => o.provider ?? "")].toSorted(
      ([, a], [, b]) => a.length - b.length,
    )
    const crowd = (items: Model[]) => !words && by.length > 1 && items.length > many
    const folds = (provider: string, items: Model[]) => crowd(items) && !unfolded.includes(provider)
    // The others are in sight as they are, and are not to stand there twice.
    const hidden = by.flatMap(([, items]) => (crowd(items) || by.length === 1 ? items : []))
    const used = long && !words ? lately.flatMap((id) => hidden.filter((o) => o.id === id)) : []
    const whole = by.filter(([provider, items]) => !folds(provider, items))
    const folded = by.filter(([provider, items]) => folds(provider, items))
    return [
      { value: "recent", label: m.coding_model_recent(), items: used },
      ...whole.map(([provider, items]) => ({
        value: `from ${provider}`,
        label: plain(providerName(provider)),
        items,
      })),
      {
        value: "folded",
        items: folded.map(([provider, items]) => ({
          id: `folded ${provider}`,
          name: providerName(provider),
          provider,
          folded: items.length,
        })),
      },
    ].filter((g) => g.items.length > 0)
  }, [models, lately, long, words, unfolded])
  const none = groups.length === 0

  return (
    <Combobox.Root
      inline
      open
      items={groups}
      // What is shown is found above.
      filter={null}
      value={models.find((o) => o.id === chosen) ?? null}
      isItemEqualToValue={(a: Model, b: Model) => a.id === b.id}
      itemToStringLabel={(o: Model) => o.name || o.id}
      inputValue={typed}
      onInputValueChange={(next, { reason }) => {
        // Choosing one is no reason to search for it.
        if (reason === "input-change" || reason === "input-clear") setTyped(next)
      }}
      onValueChange={(next: Model | null) => {
        if (next?.folded) setUnfolded((now) => [...now, next.provider!])
        else if (next) choose(next.id)
      }}
      autoHighlight={!!words}
    >
      <div className="flex min-h-0 flex-col">
        {long && (
          <InputGroup className="mx-2 mt-2 mb-1 w-auto shrink-0 max-md:h-11">
            <InputGroupAddon>
              <Search />
            </InputGroupAddon>
            <Combobox.Input
              render={<InputGroupInput />}
              // One has just asked for it. With a finger the keyboard would cover
              // what one came to see.
              // oxlint-disable-next-line jsx-a11y/no-autofocus
              autoFocus={!touch}
              placeholder={m.coding_model_search()}
              aria-label={m.coding_model_search()}
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
            />
          </InputGroup>
        )}
        {none && (
          <output className="ui px-3 py-3 text-muted-foreground">
            {words ? m.coding_model_none({ what: words }) : m.coding_models_none()}
          </output>
        )}
        <Combobox.List
          aria-label={m.coding_model()}
          hidden={none}
          className="min-h-0 overflow-y-auto overscroll-contain py-1 outline-none"
        >
          {(group: Group) => (
            <Combobox.Group
              key={group.value}
              items={group.items}
              // They belong to none of those above.
              className={cn(
                group.value === "folded" && "border-t not-first:mt-1.5 first:border-t-0",
              )}
            >
              {group.label && (
                <Combobox.GroupLabel className="label sticky -top-1 z-10 bg-popover px-3 pt-2.5 pb-1 text-muted-foreground">
                  {group.label}
                </Combobox.GroupLabel>
              )}
              <Combobox.Collection>
                {(o: Model) => (
                  <Combobox.Item
                    key={o.id}
                    value={o}
                    className="ui flex min-h-8 cursor-default items-center gap-2 px-3 py-1.5 outline-none data-highlighted:bg-accent max-md:min-h-11"
                  >
                    <span className="min-w-0 flex-1 truncate" title={plain(o.name || o.id)}>
                      {plain(o.name || o.id)}
                    </span>
                    <span className="label shrink-0 text-muted-foreground">
                      {o.folded
                        ? m.coding_model_count({ count: o.folded })
                        : [
                            // The others stand below whom they are reached through.
                            group.value === "recent" &&
                              o.provider &&
                              plain(providerName(o.provider)),
                            o.id === usual && m.coding_usual(),
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                    </span>
                    {o.folded ? (
                      <ChevronRight className="size-4 text-muted-foreground" />
                    ) : (
                      <span className="size-4 shrink-0">
                        {o.id === chosen && <Check className="size-4" />}
                      </span>
                    )}
                  </Combobox.Item>
                )}
              </Combobox.Collection>
            </Combobox.Group>
          )}
        </Combobox.List>
      </div>
    </Combobox.Root>
  )
}
