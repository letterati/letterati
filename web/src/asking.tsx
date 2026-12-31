import type { ReactNode } from "react"

import { Button } from "@/ui/button"

/** Asks before something that cannot be taken back, in the place of what asked for it. */
export const Asking = ({
  text,
  why,
  yes,
  no,
  busy,
  act,
  close,
}: {
  text: string
  /** Why it could not be done. */
  why?: ReactNode
  yes: string
  no: string
  busy: boolean
  act(): void
  close(): void
}) => (
  <div className="grid grid-cols-[minmax(0,1fr)] gap-3 border-t px-4.5 py-3.5">
    <p className="ui text-pretty wrap-anywhere">{text}</p>
    {why}
    <div className="flex flex-wrap gap-2">
      <Button
        variant="destructive"
        className="max-w-full max-md:h-11"
        disabled={busy}
        onClick={act}
      >
        <span className="truncate">{yes}</span>
      </Button>
      <Button variant="ghost" className="max-md:h-11" disabled={busy} onClick={close}>
        {no}
      </Button>
    </div>
  </div>
)
