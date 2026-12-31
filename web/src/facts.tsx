import { Fragment } from "react"

import { type Facts as Told, inline, type Value } from "@/lib/head"
import { plain } from "@/lib/plain"

const nests = (value: Value): value is Told | Value[] =>
  value !== null && typeof value === "object" && (!Array.isArray(value) || value.some(nests))

/** What an agent was told as an object, by the names it was told it by. */
export const Facts = ({ of }: { of: Told | Value[] }) => (
  <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-4 gap-y-1">
    {Object.entries(of).map(([name, value]) => (
      <Fragment key={name}>
        <dt className="label text-muted-foreground">
          {plain(Array.isArray(of) ? `${Number(name) + 1}` : name)}
        </dt>
        <dd className="code min-w-0 wrap-anywhere">
          {nests(value) ? <Facts of={value} /> : plain(inline(value))}
        </dd>
      </Fragment>
    ))}
  </dl>
)
