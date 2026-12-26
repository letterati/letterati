import { type ReactNode, useId } from "react"

/** What is pressed in the pane, where that is done with a finger. */
export const tall = "max-md:h-11 pointer-coarse:h-11"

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
    <section
      aria-labelledby={id}
      className="grid grid-cols-[minmax(0,1fr)] gap-2 border-b px-4 py-4 last:border-b-0"
    >
      <div className="flex items-center justify-between gap-2">
        <h3 id={id} className="label text-muted-foreground">
          {title}
        </h3>
        {beside}
      </div>
      {children}
    </section>
  )
}
