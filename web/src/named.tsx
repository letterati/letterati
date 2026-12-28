import { useMutation } from "@tanstack/react-query"
import { Ellipsis } from "lucide-react"
import { type ReactNode, type SubmitEvent, useRef, useState } from "react"

import { Actions, Why } from "@/models"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"
import { Input } from "@/ui/input"

/** As the core counts it, for all that is named so. */
const longestName = 64

/** A line for something that the user can name and delete, such as a passkey. */
export function Named({
  name,
  about,
  label,
  ask,
  busy,
  rename: change,
  remove,
  more,
  children,
}: {
  name: string
  /** What there is to say of it, each by itself. */
  about: string[]
  /** What its name is called. */
  label: string
  /** What is asked before it is deleted. */
  ask: string
  busy: boolean
  rename(to: string): Promise<unknown>
  remove(): void
  /** What else its menu has. */
  more?: ReactNode
  /** What there is beside the menu. */
  children?: ReactNode
}) {
  const [doing, setDoing] = useState<"rename" | "delete">()
  const field = useRef<HTMLInputElement>(null)
  const rename = useMutation({
    mutationFn: async (to: string) => await change(to),
    onSuccess: () => setDoing(undefined),
  })
  function submit(event: SubmitEvent) {
    event.preventDefault()
    const to = field.current?.value.trim()
    if (to) rename.mutate(to)
  }
  if (doing === "rename")
    return (
      <form onSubmit={submit} className="grid gap-2 border-t px-4.5 py-2 first:border-t-0">
        <div className="flex min-h-9 flex-wrap items-center gap-2">
          <Input
            ref={field}
            defaultValue={name}
            maxLength={longestName}
            aria-label={label}
            autoComplete="off"
            // oxlint-disable-next-line jsx-a11y/no-autofocus -- it was just asked for
            autoFocus
            className="min-w-0 flex-1 max-md:h-11 max-md:basis-full"
            onFocus={(e) => e.currentTarget.select()}
            onKeyDown={(e) => {
              if (e.key === "Escape" && !e.nativeEvent.isComposing) setDoing(undefined)
            }}
          />
          <Button type="submit" className="max-md:h-11" disabled={rename.isPending}>
            {m.space_save()}
          </Button>
          <Button
            type="button"
            variant="ghost"
            className="max-md:h-11"
            onClick={() => setDoing(undefined)}
          >
            {m.forward_leave()}
          </Button>
        </div>
        {rename.error && <Why reason={{ text: m.models_failed() }} />}
      </form>
    )
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3 border-t px-4.5 py-2 first:border-t-0">
      <div className="flex items-center gap-2">
        <div className="grid min-w-0 flex-1 gap-0.5">
          <span className="ui wrap-anywhere">{name}</span>
          <span className="remark flex flex-wrap gap-x-3 text-muted-foreground">
            {about.map((one) => (
              <span key={one} className="wrap-anywhere">
                {one}
              </span>
            ))}
          </span>
        </div>
        {children}
        <DropdownMenu>
          <DropdownMenuTrigger
            render={<Button variant="ghost" size="icon" className="max-md:size-11" />}
            disabled={busy}
            aria-label={m.forward_more({ name })}
          >
            <Ellipsis />
          </DropdownMenuTrigger>
          {/* The field takes the focus once it is there, and not the menu's button. */}
          <DropdownMenuContent
            align="end"
            className="w-auto min-w-36"
            finalFocus={() => field.current ?? true}
          >
            {more}
            <DropdownMenuItem onClick={() => setDoing("rename")}>
              {m.room_rename()}
            </DropdownMenuItem>
            <DropdownMenuItem variant="destructive" onClick={() => setDoing("delete")}>
              {m.passkey_delete()}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      {doing === "delete" && (
        <div className="grid gap-3 pb-1.5">
          <p role="alert" className="ui text-pretty wrap-anywhere">
            {ask}
          </p>
          <Actions>
            <Button
              variant="destructive"
              className="max-md:h-11"
              disabled={busy}
              onClick={() => {
                setDoing(undefined)
                remove()
              }}
            >
              {m.passkey_delete()}
            </Button>
            <Button variant="ghost" className="max-md:h-11" onClick={() => setDoing(undefined)}>
              {m.forward_leave()}
            </Button>
          </Actions>
        </div>
      )}
    </div>
  )
}
