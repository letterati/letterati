import { cn } from "cn"
import { ChevronRight, type LucideIcon } from "lucide-react"
import { type ReactNode, useId } from "react"

/** What is pressed in the pane, where that is done with a finger. */
export const tall = "max-md:h-11 pointer-coarse:h-11"

/** Those of the parts that belong together. Only between them there is a line. */
export const Together = ({ children }: { children: ReactNode }) => (
  <div className="grid grid-cols-[minmax(0,1fr)] border-b px-4 py-2.5 last:border-b-0">
    {children}
  </div>
)

/** A line of the details that can be pressed. Its words stand where those of the others
 * do. */
export const pressable =
  "ui -mx-2 flex min-h-9 w-[calc(100%+1rem)] items-center gap-2 px-2 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset disabled:opacity-50 max-md:min-h-11 pointer-coarse:min-h-11"

/** Says that a line opens what stands below it. */
export const Opens = ({ open }: { open: boolean }) => (
  <ChevronRight className={cn("size-3.5 shrink-0 text-muted-foreground", open && "rotate-90")} />
)

/** One of the parts that the details of a room have. */
export const Part = ({
  title,
  beside,
  children,
}: {
  title: string
  /** What can be done with all of it. */
  beside?: ReactNode
  children: ReactNode
}) => {
  const id = useId()
  return (
    <section aria-labelledby={id} className="grid grid-cols-[minmax(0,1fr)] gap-1 pb-1.5 last:pb-0">
      <div className="flex min-h-9 items-center justify-between gap-2">
        <h3 id={id} className="label text-muted-foreground">
          {title}
        </h3>
        {beside}
      </div>
      {children}
    </section>
  )
}

/** A step in a list beside the conversation, which leads to it there. */
export function StepRow({
  icon: Icon,
  what,
  code,
  onClick,
  children,
}: {
  icon: LucideIcon
  what: string
  /** It is a command or a name, and not said in words. */
  code: boolean
  /** Without it there is nowhere to go. */
  onClick?: () => void
  /** What else there is to know of it. */
  children: ReactNode
}) {
  return (
    <button
      type="button"
      title={what}
      disabled={!onClick}
      onClick={onClick}
      className="flex min-h-11 w-full min-w-0 flex-1 items-center gap-2.5 px-2 text-left outline-none enabled:hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
    >
      <Icon className="size-4 shrink-0 text-muted-foreground" />
      <span className="grid min-w-0 flex-1">
        <span className={cn("truncate", code ? "code" : "ui")}>{what}</span>
        <span className="caption truncate text-muted-foreground">{children}</span>
      </span>
    </button>
  )
}
