import type { ReactNode } from "react"

/** Something about the room, over the box, and what can be done about it. */
export const Note = ({ text, children }: { text: string; children?: ReactNode }) => (
  <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2 bg-muted py-2.5 pr-2.5 pl-3.5">
    <p className="ui min-w-60 flex-1 text-pretty wrap-anywhere">{text}</p>
    {children}
  </div>
)
