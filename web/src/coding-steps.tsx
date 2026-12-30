import type { ReactNode } from "react"

import { SignIn } from "@/coding-sign-in"
import { Command } from "@/command"
import { m } from "@/paraglide/messages"
import type { CodingStanding } from "@rpc/letterati/v1/coding_agents_pb"
import type { Space } from "@rpc/letterati/v1/spaces_pb"

/** What there is to do on a machine before a coding agent can work there, one
 * thing after the other. The last of it is done here. */
export function Steps({
  standing: { vendor, installed, installCommand },
  spaceId,
  space,
  on,
  children,
}: {
  standing: CodingStanding
  spaceId: string
  space: string
  /** Nobody logs in to one that the core made: into a container one gets only from the
   * computer the core runs on, and into a machine of Kibotos Cloud with its program. */
  on?: Space
  /** What to do here once that is done. */
  children: ReactNode
}) {
  return (
    <ol className="ui grid list-decimal grid-cols-[minmax(0,1fr)] gap-3 pl-5 marker:text-muted-foreground">
      {installed ? (
        <li>
          <SignIn spaceId={spaceId} vendor={vendor} />
        </li>
      ) : (
        installCommand && (
          <li>
            <Step
              text={
                on?.container
                  ? m.coding_run_host()
                  : on?.kibotos
                    ? m.coding_run_kibo()
                    : m.coding_step_install({ space })
              }
            >
              <Command>{installCommand}</Command>
            </Step>
          </li>
        )
      )}
      <li>{children}</li>
    </ol>
  )
}

/** A short command stands behind what is said of it, a long one below. */
const Step = ({ text, children }: { text: string; children: ReactNode }) => (
  <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
    <p className="text-pretty">{text}</p>
    {children}
  </div>
)
