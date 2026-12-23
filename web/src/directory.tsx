import { Autocomplete } from "@base-ui/react/autocomplete"
import { useEffect, useId, useState } from "react"

import { isMissing, useDirectory } from "@/lib/coding"
import { split, whole } from "@/lib/path"
import { m } from "@/paraglide/messages"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"

/** What was typed, once nothing more was for a moment. */
function useRested(value: string) {
  const [rested, setRested] = useState(value)
  useEffect(() => {
    const timer = setTimeout(() => setRested(value), 150)
    return () => clearTimeout(timer)
  }, [value])
  return rested
}

/** Where on a machine to work: one of the directories used lately, or a path,
 * with what is there offered while one types. */
export function Directory({
  spaceId,
  path,
  recent,
  wrong,
  set,
}: {
  spaceId: string
  path: string
  recent: string[]
  /** Why it cannot be this. */
  wrong?: string
  set(path: string): void
}) {
  const id = useId()
  const [open, setOpen] = useState(false)
  /** Until one types, the field has what was chosen before, and the others are
   * offered. */
  const [typed, setTyped] = useState(false)
  const asked = useRested(path)
  const can = whole(asked)
  const { parent, rest } = split(asked)
  const beside = useDirectory(spaceId, parent, can && typed && parent !== "")
  const there = useDirectory(spaceId, asked, can)

  const names = (typed && can && beside.data?.names) || []
  const items = typed
    ? names.filter((n) => n.toLowerCase().startsWith(rest.toLowerCase())).map((n) => parent + n)
    : recent.filter((p) => p !== path)
  const missing = isMissing(there.error)
  const problem =
    wrong ??
    (open || !path || path !== asked
      ? undefined
      : !can
        ? m.coding_directory_whole()
        : missing
          ? m.coding_directory_missing()
          : there.error
            ? m.coding_directory_failed()
            : undefined)

  return (
    <Field data-invalid={!!problem || undefined}>
      <FieldLabel htmlFor={id}>{m.coding_directory()}</FieldLabel>
      <Autocomplete.Root
        items={items}
        // They are filtered here, by the end of the path alone.
        mode="none"
        value={path}
        open={open && items.length > 0}
        openOnInputClick
        onOpenChange={(next, { reason }) => {
          // Behind a directory come those in it.
          if (reason !== "item-press") setOpen(next)
        }}
        onValueChange={(next, { reason }) => {
          // It closes the list, and is not to take away what was typed.
          if (reason === "escape-key") return
          const chosen = reason === "item-press"
          if (chosen && !typed) setOpen(false)
          else {
            setTyped(true)
            setOpen(true)
          }
          set(chosen && typed ? `${next}/` : next)
        }}
      >
        <Autocomplete.Input
          id={id}
          render={<Input />}
          placeholder={m.coding_directory_hint()}
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
          aria-invalid={!!problem || undefined}
          className="code max-md:h-11"
        />
        <Autocomplete.Portal>
          <Autocomplete.Positioner align="start" sideOffset={4} className="z-50">
            <Autocomplete.Popup className="max-h-[min(var(--available-height),18rem)] w-(--anchor-width) overflow-y-auto bg-popover p-1 text-popover-foreground shadow-md outline-none">
              {!typed && (
                <p className="label px-2 py-1 text-muted-foreground">{m.coding_recent()}</p>
              )}
              <Autocomplete.List>
                {(item: string) => (
                  <Autocomplete.Item
                    key={item}
                    value={item}
                    className="code flex min-h-8 cursor-default items-center px-2 wrap-anywhere outline-none data-highlighted:bg-accent pointer-coarse:min-h-11"
                  >
                    {typed ? split(item).rest : item}
                  </Autocomplete.Item>
                )}
              </Autocomplete.List>
              {typed && beside.data?.more && (
                <p className="label px-2 py-1 text-muted-foreground">{m.coding_directory_more()}</p>
              )}
            </Autocomplete.Popup>
          </Autocomplete.Positioner>
        </Autocomplete.Portal>
      </Autocomplete.Root>
      {problem ? (
        <FieldError>{problem}</FieldError>
      ) : (
        there.data?.repository &&
        path === asked && <FieldDescription>{m.coding_directory_repository()}</FieldDescription>
      )}
    </Field>
  )
}
