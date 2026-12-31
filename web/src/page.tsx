import { Link, type LinkProps } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft, ChevronRight } from "lucide-react"
import type { ReactNode, Ref } from "react"

import { m } from "@/paraglide/messages"
import { buttonVariants } from "@/ui/button"

/** A page to look things up or set them, not to talk. */
export function Page({
  title,
  back,
  search,
  below,
  above,
  scroller,
  columns,
  children,
}: {
  title: ReactNode
  back: LinkProps["to"]
  /** What was chosen on the page it leads back to. */
  search?: Record<string, unknown>
  /** The side does not lead to this page, so it has a way back everywhere. */
  below?: boolean
  /** What stays where it is while the rest scrolls. */
  above?: ReactNode
  scroller?: Ref<HTMLDivElement>
  /** Where there is room for them, what is in it are columns: they have all of the page,
   * and each of them scrolls by itself (`columns.tsx`). */
  columns?: boolean
  children: ReactNode
}) {
  return (
    <div className="grid h-full grid-cols-[minmax(0,1fr)] grid-rows-[auto_auto_minmax(0,1fr)]">
      <header className="flex h-13 items-center gap-1 border-b px-6 max-md:px-1.5">
        <Link
          to={back}
          search={search as LinkProps["search"]}
          aria-label={m.nav_back()}
          className={cn(
            buttonVariants({ variant: "ghost", size: "icon" }),
            "max-md:size-11",
            below ? "md:-ml-2" : "md:hidden",
          )}
        >
          <ArrowLeft />
        </Link>
        <h1 className="ui-strong flex min-w-0 items-center gap-2.5">{title}</h1>
      </header>
      {/* Its row is there without it, too, and has no height then. */}
      <div className={cn(above && "px-6 pt-7 max-md:px-3.5 max-md:pt-5")}>
        <div className="mx-auto max-w-190">{above}</div>
      </div>
      <div
        ref={scroller}
        className={cn(
          "overflow-y-auto px-6 pb-12 max-md:px-3.5",
          above ? "mt-4" : "pt-7 max-md:pt-5",
          columns && "lg:overflow-hidden lg:p-0",
        )}
      >
        <div
          className={cn(
            "mx-auto grid max-w-190 grid-cols-[minmax(0,1fr)]",
            columns && "lg:h-full lg:max-w-none",
          )}
        >
          {children}
        </div>
      </div>
    </div>
  )
}

/** One of the things a page is about. */
export const Part = ({ title, children }: { title: string; children: ReactNode }) => (
  <section aria-label={title} className="grid grid-cols-[minmax(0,1fr)] gap-3">
    <h2 className="ui-strong">{title}</h2>
    {children}
  </section>
)

export const Card = ({ label, children }: { label?: string; children: ReactNode }) => (
  <section aria-label={label} className="border bg-card">
    {children}
  </section>
)

export const lineOf =
  "ui flex min-h-13 flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t px-4.5 py-2 first:border-t-0"

/** A line that leads somewhere, or opens something. */
export const pressable =
  "outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"

export const Line = ({
  label,
  note,
  children,
}: {
  label: string
  note?: string
  children: ReactNode
}) => (
  <div className={lineOf}>
    <span className="grid gap-0.5">
      {label}
      {note && <span className="remark text-pretty text-muted-foreground">{note}</span>}
    </span>
    {children}
  </div>
)

/** A line that leads to another page, with what there is to say of that. */
export const Onward = ({
  label,
  children,
  ...to
}: Pick<LinkProps, "to" | "params"> & { label: string; children?: ReactNode }) => (
  <Link {...to} className={cn(lineOf, pressable, "flex-nowrap")}>
    <span className="shrink-0">{label}</span>
    <span className="flex min-w-0 items-center gap-2.5 text-muted-foreground">
      <span className="truncate">{children}</span>
      <ChevronRight className="size-4 shrink-0" />
    </span>
  </Link>
)
