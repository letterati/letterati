import type { ReactNode } from "react"

import { Command } from "@/command"
import { m } from "@/paraglide/messages"
import { type CodingStanding, CodingVendor } from "@rpc/letterati/v1/coding_agents_pb"

/** What there is to do on a machine before a coding agent can work there, one
 * thing after the other. The last of it is done here. */
export function Steps({
  standing: { vendor, installed, installCommand, signInCommand },
  space,
  container,
  children,
}: {
  standing: CodingStanding
  space: string
  /** One gets into it only from the computer the core runs on. */
  container: boolean
  /** What to do here once that is done. */
  children: ReactNode
}) {
  const command = installed ? signInCommand : installCommand
  const say = installed ? m.coding_step_run : m.coding_step_install
  return (
    <ol className="ui grid list-decimal grid-cols-[minmax(0,1fr)] gap-3 pl-5 marker:text-muted-foreground">
      {command && (
        <li>
          <Step text={container ? m.coding_run_host() : say({ space })}>
            <Command>{command}</Command>
          </Step>
        </li>
      )}
      {/* The others ask for it by themselves. */}
      {installed && vendor === CodingVendor.PI && (
        <li>
          <Step text={m.coding_pi_login()}>
            <Command>/login</Command>
            <p className="caption basis-full text-pretty text-muted-foreground">
              {m.coding_pi_key()}
            </p>
          </Step>
        </li>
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
