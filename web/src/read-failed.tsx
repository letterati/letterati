import { cn } from "cn"

import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

/** What could not be read, and another try. Whoever shows it takes it away meanwhile, as a
 * query does that has nothing yet. */
export const ReadFailed = ({
  text = m.read_failed(),
  again,
  className,
}: {
  text?: string
  again(): unknown
  className?: string
}) => (
  <div className={cn("ui flex flex-wrap items-center gap-x-3 gap-y-2", className)}>
    <p role="alert" className="text-stuck">
      {text}
    </p>
    <Button variant="outline" className="max-md:h-11" onClick={() => void again()}>
      {m.first_again()}
    </Button>
  </div>
)
