import { useMutation } from "@tanstack/react-query"
import { useLocation } from "@tanstack/react-router"
import { cn } from "cn"

import { Command } from "@/command"
import { api, nameOf, usePrograms, vendors } from "@/lib/coding"
import { touch } from "@/lib/look"
import { hrefOfSpace, type Task } from "@/lib/terminal-page"
import { Actions, Why } from "@/models"
import { m } from "@/paraglide/messages"
import type { CodingVendor } from "@rpc/letterati/v1/coding_agents_pb"
import { Button, buttonVariants } from "@/ui/button"

/** Signing in with a coding agent in a Space: in a terminal where its own program asks, or
 * with a code that the user enters at the vendor's. */
export function useSignIn(spaceId: string, vendor: CodingVendor) {
  const { data } = usePrograms(spaceId)
  const program = data?.find((p) => p.standing?.vendor === vendor)
  const begin = useMutation({ mutationFn: () => api.beginCodingSignIn({ spaceId, vendor }) })
  const cancel = useMutation({ mutationFn: () => api.cancelCodingSignIn({ spaceId, vendor }) })
  return { spaceId, vendor, program, begin, cancel }
}

type SigningIn = ReturnType<typeof useSignIn>

const waits = ({ program }: SigningIn) =>
  program?.signIn && !program.signIn.failed ? program.signIn : undefined

/** The way to a terminal where the user does something with a coding agent. */
function TaskButton({ spaceId, vendor, what }: Task & { spaceId: string }) {
  const back = useLocation({ select: (l) => l.href })
  const { name } = vendors[vendor]!
  const [says, label] =
    what === "install"
      ? [m.coding_install(), m.coding_install_with({ name })]
      : [m.coding_sign_in(), m.coding_sign_in_with({ name })]
  return (
    <a
      href={hrefOfSpace(spaceId, { task: { what, vendor }, back })}
      {...(!touch && { target: "_blank", rel: "noopener" })}
      aria-label={label}
      className={cn(buttonVariants({ variant: "outline" }), "max-md:h-11")}
    >
      {says}
    </a>
  )
}

/** Runs the installer of its vendor. */
export const InstallButton = ({ spaceId, vendor }: { spaceId: string; vendor: CodingVendor }) => (
  <TaskButton spaceId={spaceId} vendor={vendors[nameOf(vendor)]!.id} what="install" />
)

/** The button that begins it, while no code waits. */
export function SignInButton({ of }: { of: SigningIn }) {
  const { spaceId, vendor, program, begin } = of
  const { id, name } = vendors[nameOf(vendor)]!
  if (waits(of)) return null
  if (!program || program.byCode)
    return (
      <Button
        variant="outline"
        className="max-md:h-11"
        disabled={!program || begin.isPending}
        aria-label={m.coding_sign_in_with({ name })}
        onClick={() => begin.mutate()}
      >
        {m.coding_sign_in()}
      </Button>
    )
  return <TaskButton spaceId={spaceId} vendor={id} what="signin" />
}

/** The code that waits to be entered, or that there is none. */
export function SignInCode({ of }: { of: SigningIn }) {
  const { program, begin, cancel } = of
  const code = waits(of)
  if (!code) {
    const failed = !!begin.error || !!program?.signIn?.failed
    if (!failed || begin.isPending) return null
    return <Why reason={{ text: m.coding_sign_in_failed() }} />
  }
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
      <p className="ui text-pretty">{m.coding_sign_in_code()}</p>
      <Command>{code.code}</Command>
      {cancel.error && <Why reason={{ text: m.models_failed() }} />}
      <Actions>
        <a
          href={code.url}
          target="_blank"
          rel="noopener noreferrer"
          className={cn(buttonVariants(), "max-w-full max-md:h-11")}
        >
          <span className="truncate">
            {m.terminal_link({ host: URL.canParse(code.url) ? new URL(code.url).host : code.url })}
          </span>
        </a>
        <Button
          variant="ghost"
          className="max-md:h-11"
          disabled={cancel.isPending}
          onClick={() => cancel.mutate()}
        >
          {m.coding_sign_in_cancel()}
        </Button>
      </Actions>
    </div>
  )
}

/** Both, one below the other. */
export function SignIn({ spaceId, vendor }: { spaceId: string; vendor: CodingVendor }) {
  const of = useSignIn(spaceId, vendor)
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] justify-items-start gap-3 *:max-w-full">
      <SignInCode of={of} />
      <SignInButton of={of} />
    </div>
  )
}
