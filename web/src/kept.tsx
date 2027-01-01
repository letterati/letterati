import { type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt"
import { Link, type LinkProps } from "@tanstack/react-router"
import { cn } from "cn"
import { type ReactNode, useState } from "react"

import { Column, lit, ringed, useColumns, walk } from "@/columns"
import { when } from "@/lib/when"
import { Options } from "@/options"
import { m } from "@/paraglide/messages"

// What an agent keeps for itself, to look at and not to change: all there is, one of it as
// it was in one version, and what every version changed.

/** All there is. */
export const Listed = ({ label, children }: { label: string; children: ReactNode }) => {
  const columns = useColumns()
  return (
    <Column
      place="kept"
      label={label}
      className="max-lg:max-h-96 max-lg:overflow-y-auto max-lg:border max-lg:bg-card"
      onKeyDown={(event) => walk(event, columns > 1)}
    >
      {children}
    </Column>
  )
}

/** Some of it that is of one kind. */
export const Group = ({ title, children }: { title: string; children: ReactNode }) => (
  <section aria-label={title}>
    <h2 className="label border-b px-4.5 pt-5 pb-2 text-muted-foreground">{title}</h2>
    {children}
  </section>
)

type To = Pick<LinkProps, "to" | "params" | "search">

const Entry = ({
  to,
  id,
  chosen,
  ref,
  children,
}: {
  to: To
  id: string | number
  chosen: boolean
  ref?(row: HTMLAnchorElement | null): void
  children: ReactNode
}) => (
  <Link
    {...to}
    ref={ref}
    replace
    resetScroll={false}
    data-line={id}
    aria-current={chosen || undefined}
    className={cn("ui grid gap-0.5 border-b px-4.5 py-2.5", ringed, lit(chosen))}
  >
    {children}
  </Link>
)

const Time = ({ at }: { at?: Timestamp }) =>
  at && (
    <span className="label shrink-0 text-muted-foreground tabular-nums">
      {when(timestampMs(at), "short")}
    </span>
  )

/** Whoever comes by a link finds it in a long list. */
export const toView = (row: HTMLElement | null) => row?.scrollIntoView({ block: "nearest" })

/** One of it, by its name. */
export function Thing({
  to,
  name,
  note,
  at,
  chosen,
  children,
}: {
  to: To
  name: string
  note?: string
  at?: Timestamp
  chosen: boolean
  /** What it is about, in two lines at most. */
  children?: string
}) {
  // Later on the list stays where it is.
  const [sought] = useState(chosen)
  return (
    <Entry to={to} id={name} chosen={chosen} ref={sought ? toView : undefined}>
      <span className="flex items-baseline justify-between gap-3">
        <span className="ui-strong min-w-0 truncate">{name}</span>
        <Time at={at} />
      </span>
      {note && <span className="label truncate text-muted-foreground">{note}</span>}
      {children && (
        <span className="line-clamp-2 wrap-anywhere text-muted-foreground">{children}</span>
      )}
    </Entry>
  )
}

/** What it has been, the newest first. */
export function Past<V>({
  versions,
  of,
  chosen,
  to,
  children,
}: {
  versions: V[]
  of(version: V): { version: number; at?: Timestamp }
  chosen?: number
  to(version: number): To
  /** What a version changed. */
  children(version: V): ReactNode
}) {
  const columns = useColumns()
  return (
    <Column
      place="past"
      label={m.all_versions()}
      head={
        <h2 className="label flex min-h-13 items-center text-muted-foreground lg:px-4.5">
          {m.all_versions()}
        </h2>
      }
      className="max-lg:border max-lg:bg-card"
      onKeyDown={(event) => walk(event, columns > 1)}
    >
      {versions.map((one, i) => {
        const { version, at } = of(one)
        return (
          <Entry key={version} id={version} to={to(version)} chosen={version === chosen}>
            <span className="flex items-baseline justify-between gap-3">
              <span className="flex min-w-0 items-baseline gap-2">
                {m.memory_version({ version })}
                {i === 0 && (
                  <span className="label text-muted-foreground">{m.version_latest()}</span>
                )}
              </span>
              <Time at={at} />
            </span>
            {children(one)}
          </Entry>
        )
      })}
    </Column>
  )
}

/** Whether one reads a version, or what it changed. */
export type View = "whole" | "changes"

/** What a version is headed by. */
export const Heading = ({
  name,
  view,
  setView,
  children,
}: {
  name: string
  /** Nothing where there is only the one thing to read. */
  view?: View
  setView(view: View): void
  /** What there is to say of it. */
  children: ReactNode
}) => (
  <div className="flex min-h-13 flex-wrap items-center justify-between gap-x-4 gap-y-2 max-lg:pb-3 lg:px-4.5 lg:py-2">
    <div className="flex min-w-0 flex-wrap items-baseline gap-x-4 gap-y-0.5">
      <h2 className="ui-strong wrap-anywhere">{name}</h2>
      <p className="label flex min-w-0 flex-wrap gap-x-3 text-muted-foreground tabular-nums">
        {children}
      </p>
    </div>
    {view && (
      <Options<View>
        label={m.version_view()}
        value={view}
        options={[
          ["whole", m.version_whole()],
          ["changes", m.version_changes()],
        ]}
        onChange={setView}
      />
    )}
  </div>
)

/** Which version it is, and when that was written. */
export const Which = ({ version, at }: { version: number; at?: Timestamp }) => (
  <>
    <span>{m.memory_version({ version })}</span>
    {at && <span>{when(timestampMs(at))}</span>}
  </>
)
