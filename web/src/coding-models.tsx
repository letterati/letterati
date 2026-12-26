import { Combobox } from "@base-ui/react/combobox"
import { Radio } from "@base-ui/react/radio"
import { RadioGroup } from "@base-ui/react/radio-group"
import { cn } from "cn"
import { Check, ChevronRight, Search } from "lucide-react"
import { Fragment, useMemo, useState } from "react"

import { arrange, type Group, many, type Model, providerName, type Row } from "@/lib/coding-models"
import { touch } from "@/lib/look"
import { plain } from "@/lib/plain"
import { m } from "@/paraglide/messages"
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/ui/input-group"

/** The models to choose from: those used lately, and then all, by whom they are
 * reached through. */
export function Models({
  models,
  recent,
  chosen,
  usual,
  listed,
  open,
  choose,
}: {
  models: Model[]
  /** The ids of those chosen lately, the latest first. */
  recent: string[]
  /** The one that applies, empty when that is not known. */
  chosen: string
  /** The one that applies when none is chosen. */
  usual: string
  /** Whether the one that applies is among those the machine told of. */
  listed: boolean
  /** They stand on a page, and nobody opened them just now. */
  open: boolean
  choose(model: Model): void
}) {
  const [typed, setTyped] = useState("")
  const [unfolded, setUnfolded] = useState<string[]>([])
  // Nothing is to move under the finger when one is chosen.
  const [lately] = useState(() => [...new Set([chosen, ...recent])])
  const long = models.length > many
  const words = typed.trim()

  const groups = useMemo(
    () => arrange(models, { typed, lately, unfolded }),
    [models, typed, lately, unfolded],
  )
  const none = groups.length === 0
  /** What there is to say of one besides its name. */
  const about = (o: Row, from: boolean) =>
    [
      // The others stand below whom they are reached through.
      from && o.provider && providerName(o.provider),
      o.id === usual && m.coding_usual(),
      o.id === chosen && !listed && m.coding_model_unlisted(),
    ]
      .filter(Boolean)
      .join(" · ")

  // The keys of the list below are those of the field one searches in, or of what
  // it was opened in. On a page a short one has neither.
  if (open && !long && !none)
    return (
      <RadioGroup
        aria-label={m.coding_model()}
        value={chosen}
        onValueChange={(id) => choose(models.find((o) => o.id === id)!)}
        className="grid py-1"
      >
        {groups.map((group) => (
          <Fragment key={group.value}>
            {group.label && groups.length > 1 && (
              <span aria-hidden className="label px-3 pt-2.5 pb-1 text-muted-foreground">
                {group.label}
              </span>
            )}
            {group.items.map((o) => (
              <Radio.Root
                key={o.id}
                value={o.id}
                className={cn(line, "text-left hover:bg-accent focus-visible:bg-accent")}
              >
                <Inside of={o} about={about(o, false)} chosen={o.id === chosen} />
              </Radio.Root>
            ))}
          </Fragment>
        ))}
      </RadioGroup>
    )

  return (
    <Combobox.Root
      inline
      open
      items={groups}
      // What is shown is found above.
      filter={null}
      value={models.find((o) => o.id === chosen) ?? null}
      isItemEqualToValue={(a: Row, b: Row) => a.id === b.id}
      itemToStringLabel={(o: Row) => o.name || o.id}
      inputValue={typed}
      onInputValueChange={(next, { reason }) => {
        // Choosing one is no reason to search for it.
        if (reason === "input-change" || reason === "input-clear") setTyped(next)
      }}
      onValueChange={(next: Row | null) => {
        if (next?.folded) setUnfolded((now) => [...now, next.provider])
        else if (next) choose(next)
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
              autoFocus={!touch && !open}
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
              // One pressed it to see what is in it.
              ref={group.value === `from ${unfolded.at(-1)}` ? toTop : undefined}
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
                {(o: Row) => (
                  <Combobox.Item
                    key={o.id}
                    value={o}
                    className={cn(line, "scroll-mt-8 data-highlighted:bg-accent")}
                  >
                    <Inside
                      of={o}
                      about={about(o, group.value === "lately")}
                      chosen={o.id === chosen}
                    />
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

const line =
  "ui flex min-h-8 cursor-default items-center gap-2 px-3 py-1.5 outline-none max-md:min-h-11 pointer-coarse:min-h-11"

const Inside = ({
  of: { id, name, folded },
  about,
  chosen,
}: {
  of: Row
  about: string
  chosen: boolean
}) => (
  <>
    <span className="min-w-0 flex-1 truncate" title={plain(name || id)}>
      {plain(name || id)}
    </span>
    <span className="label shrink-0 text-muted-foreground">
      {folded ? m.coding_model_count({ count: folded }) : about}
    </span>
    {folded ? (
      <ChevronRight className="size-4 text-muted-foreground" />
    ) : (
      <span className="size-4 shrink-0">{chosen && <Check className="size-4" />}</span>
    )}
  </>
)

const toTop = (group: HTMLElement | null) => group?.scrollIntoView({ block: "start" })
