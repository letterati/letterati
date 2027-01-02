import { type ComponentProps, type ReactNode, useId } from "react"

import { Outside } from "@/models"
import { m } from "@/paraglide/messages"
import { Field, FieldDescription, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"

/** A key of somebody's, which is not shown as it is typed. */
export function KeyField({
  label,
  page,
  note,
  button,
  set,
  ...input
}: {
  label: string
  /** Where one gets it. */
  page?: string
  note?: ReactNode
  /** Stands beside it, where nothing else is left to fill in. */
  button?: ReactNode
  set(key: string): void
} & ComponentProps<typeof Input>) {
  const id = useId()
  return (
    <Field>
      <div className="flex items-baseline justify-between gap-4">
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        {page && <Outside href={page}>{m.key_get()}</Outside>}
      </div>
      <div className="flex gap-2">
        <Input
          id={id}
          type="password"
          autoComplete="off"
          onChange={(e) => set(e.target.value)}
          aria-describedby={note ? `${id}-note` : undefined}
          className="code min-w-0 flex-1 max-md:h-11"
          {...input}
        />
        {button}
      </div>
      {note && <FieldDescription id={`${id}-note`}>{note}</FieldDescription>}
    </Field>
  )
}
