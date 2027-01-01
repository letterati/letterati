import { cn } from "cn"
import { ChevronRight, File as Icon, Folder } from "lucide-react"
import type { ComponentProps, ReactNode } from "react"

// The lines of a tree of files. Each tree makes its own, since what is in a directory comes
// from somewhere else each time, and lines differ in what stands behind the name.

/** How a line looks, whether something can be done with it or not. */
export const row =
  "flex min-h-8 w-full items-center gap-2 pr-4 text-left max-md:min-h-11 pointer-coarse:min-h-11"

/** And how far in it begins. */
export const indented = (depth: number) => ({ paddingLeft: 12 + depth * 18 })

/** A directory, which opens and closes. */
export const Branch = ({
  depth,
  open,
  className,
  children,
  ...rest
}: { depth: number; open: boolean } & ComponentProps<"button">) => (
  <button
    type="button"
    aria-expanded={open}
    style={indented(depth)}
    className={cn(row, className)}
    {...rest}
  >
    <ChevronRight className={cn("size-4 shrink-0 text-muted-foreground", open && "rotate-90")} />
    <Folder className="size-4 shrink-0 text-muted-foreground" />
    {children}
  </button>
)

/** What is in the line of a file, in line with the directories beside it. */
export const Leaf = ({ children }: { children: ReactNode }) => (
  <>
    <span className="w-4 shrink-0" />
    <Icon className="size-4 shrink-0 text-muted-foreground" />
    {children}
  </>
)
