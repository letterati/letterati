import type { ReactNode } from "react"

import { InstallButton, SignIn } from "@/coding-sign-in"
import type { CodingStanding } from "@rpc/letterati/v1/coding_agents_pb"

/** What there is to do on a machine before a coding agent can work there, one
 * thing after the other. The last of it is done here. */
export const Steps = ({
  standing: { vendor, installed },
  spaceId,
  children,
}: {
  standing: CodingStanding
  spaceId: string
  /** What to do here once that is done. */
  children: ReactNode
}) => (
  <ol className="ui grid list-decimal grid-cols-[minmax(0,1fr)] gap-3 pl-5 marker:text-muted-foreground">
    <li>
      {installed ? (
        <SignIn spaceId={spaceId} vendor={vendor} />
      ) : (
        <InstallButton spaceId={spaceId} vendor={vendor} />
      )}
    </li>
    <li>{children}</li>
  </ol>
)
