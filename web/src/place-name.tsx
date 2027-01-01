import { createContext, use } from "react"

import type { Place } from "@/lib/marks"

/** Opens a file in the pane beside the conversation, where there is one. */
export const Opening = createContext<((place: Place) => void) | undefined>(undefined)

/** Where a file is, as the user wrote it, which leads there. */
export function PlaceName({ place, children }: { place: Place; children: string }) {
  const open = use(Opening)
  if (!open) return <span className="code">{children}</span>
  return (
    <span
      // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a long path goes on in the next line, which a <button> does not
      role="button"
      tabIndex={0}
      className="code cursor-pointer text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
      onClick={() => open(place)}
      onKeyDown={(event) => {
        if (event.key !== "Enter" && event.key !== " ") return
        event.preventDefault()
        open(place)
      }}
    >
      {children}
    </span>
  )
}
