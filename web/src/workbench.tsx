import { useLocation } from "@tanstack/react-router"
import { SquareTerminal, X } from "lucide-react"
import { type ReactNode, type RefObject, useEffect, useRef, useState } from "react"

import type { CodingPlace } from "@/coding-place"
import { SignInButton, SignInCode, useSignIn } from "@/coding-sign-in"
import { lookAgain, nameOf, vendors } from "@/lib/coding"
import { touch } from "@/lib/look"
import { plain } from "@/lib/plain"
import { hrefOfSpace, type Task, type Told } from "@/lib/terminal-page"
import { m } from "@/paraglide/messages"
import { Side, useWide } from "@/beside"
import { FrameTools, TerminalFrame, useToggle } from "@/terminal-frame"
import type { CodingVendor } from "@rpc/letterati/v1/coding_agents_pb"
import { Button, buttonVariants } from "@/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/ui/tooltip"

const id = "workbench"

/** What is open beside the page of a new room: the terminal of the machine, or what is to be
 * done there before a coding agent can work, for the one and the machine it was opened for. */
type Open = { what: "terminal" } | { what: "setup"; of: string }

/** What a coding agent lacks where it is to work, which is done one after the other. */
const lacking = ({ standing }: CodingPlace): Task["what"] | undefined =>
  !standing || standing.failure
    ? undefined
    : !standing.installed
      ? "install"
      : standing.signedIn
        ? undefined
        : "signin"

/** What there is beside the page of a new room, where there is room for it. */
export function useWorkbench(vendor: string | undefined, place: CodingPlace, on: boolean) {
  const beside = useWide()
  const [open, setOpen] = useState<Open>()
  const { space } = place
  const of = `${space?.id} ${vendor}`
  const step = vendor ? lacking(place) : undefined
  const can = on && beside && !!vendor && !!space
  // Done, or for another: what is open is not to come back by itself.
  const over = open?.what === "setup" && (open.of !== of || !step)
  if (over) setOpen(undefined)
  const shown = can && !over ? open : undefined
  const toggle = () => setOpen(shown?.what === "terminal" ? undefined : { what: "terminal" })
  useToggle(can, toggle)
  return {
    /** There is room for it, or else it is a page of its own. */
    beside: can,
    terminal: shown?.what === "terminal",
    /** What is being done for the coding agent. */
    step: shown?.what === "setup" ? step : undefined,
    toggle,
    setUp: () => setOpen({ what: "setup", of }),
    close: () => setOpen(undefined),
  }
}

type Workbench = ReturnType<typeof useWorkbench>

/** Opens the terminal of the machine that was chosen, and shuts it again. */
export function WorkbenchButton({
  bench: { beside, terminal, toggle },
  place: { space, directory },
}: {
  bench: Workbench
  place: CodingPlace
}) {
  const back = useLocation({ select: (l) => l.href })
  if (!space) return null
  const look = "text-muted-foreground max-md:size-11 pointer-coarse:size-11"
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          beside ? (
            <Button
              variant="ghost"
              size="icon"
              aria-label={m.terminal()}
              aria-expanded={terminal}
              aria-controls={id}
              className={look}
              onClick={toggle}
            />
          ) : (
            <a
              href={hrefOfSpace(space.id, { back, directory })}
              {...(!touch && { target: "_blank", rel: "noopener" })}
              aria-label={m.terminal()}
              className={buttonVariants({ variant: "ghost", size: "icon", className: look })}
            />
          )
        }
      >
        <SquareTerminal />
      </TooltipTrigger>
      <TooltipContent>{m.terminal()}</TooltipContent>
    </Tooltip>
  )
}

interface Shown {
  bench: Workbench
  place: CodingPlace
  /** What one goes on writing in once it is shut. */
  field: RefObject<HTMLTextAreaElement | null>
}

/** The pane itself, if something is open in it. */
export const WorkbenchPane = (all: Shown) =>
  all.place.space && (all.bench.terminal || all.bench.step) ? <Pane {...all} /> : null

function Pane({
  bench: { step, toggle, close },
  place: { space: on, directory, standing },
  field,
}: Shown) {
  const at = useRef<HTMLElement>(null)
  const space = on!
  useEffect(
    () => () => {
      // Whoever was in it is nowhere now. Who shut it with its button is still there.
      if (!touch && document.activeElement === document.body)
        field.current?.focus({ preventScroll: true })
    },
    [field],
  )
  const names = { spaceId: space.id, space: plain(space.place!.name), close }
  return (
    <Side at={at} id={id} label={m.aside_title()}>
      {step ? (
        <Setup
          key={`${space.id} ${step}`}
          {...names}
          vendor={standing!.vendor}
          what={step}
          toggle={toggle}
        />
      ) : (
        <Framed
          key={space.id}
          {...names}
          title={m.terminal()}
          directory={directory}
          hear={({ toggle: pressed }) => pressed && toggle()}
        />
      )}
    </Side>
  )
}

interface In {
  spaceId: string
  space: string
  close(): void
}

/** One step of it. The next follows by itself, and the pane goes after the last. */
function Setup({
  vendor,
  what,
  toggle,
  ...at
}: In & { vendor: CodingVendor; what: Task["what"]; toggle(): void }) {
  const of = useSignIn(at.spaceId, vendor)
  const { id: called, name } = vendors[nameOf(vendor)]!
  const title = (what === "install" ? m.coding_install_with : m.coding_sign_in_with)({ name })
  if (what === "signin" && of.program?.byCode !== false)
    return (
      <>
        <Head title={title} {...at} />
        {of.program ? (
          <ByCode of={of} />
        ) : (
          <output className="ui px-4 py-3 text-muted-foreground">{m.work_loading()}</output>
        )}
      </>
    )
  return (
    <Framed
      {...at}
      title={title}
      task={{ what, vendor: called }}
      hear={({ done, toggle: pressed }) => {
        if (pressed) toggle()
        // Should that fail, its page still says that it is done.
        if (done) lookAgain(at.spaceId).catch(() => {})
      }}
    />
  )
}

/** Asks for a code at once: whoever came here wants to sign in. */
function ByCode({ of }: { of: ReturnType<typeof useSignIn> }) {
  const begun = useRef(false)
  const { program, begin } = of
  const waits = !!program?.signIn && !program.signIn.failed
  const { mutate } = begin
  useEffect(() => {
    if (begun.current) return
    begun.current = true
    if (!waits) mutate()
  }, [waits, mutate])
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] justify-items-start gap-3 overflow-y-auto px-4 py-3 *:max-w-full">
      <SignInCode of={of} />
      <SignInButton of={of} />
    </div>
  )
}

const Head = ({
  title,
  space,
  close,
  children,
}: Pick<In, "space" | "close"> & { title: string; children?: ReactNode }) => (
  <div className="flex h-14 shrink-0 items-center gap-1 border-b pr-2 pl-4">
    <h2 className="ui-strong shrink-0">{title}</h2>
    <span className="label min-w-0 flex-1 truncate px-1 text-muted-foreground">{space}</span>
    {children}
    <Button
      variant="ghost"
      size="icon-sm"
      aria-label={m.dialog_close()}
      className="text-muted-foreground pointer-coarse:size-11"
      onClick={close}
    >
      <X />
    </Button>
  </div>
)

/** A terminal of the machine, or one that is there for a task. */
function Framed({
  title,
  spaceId,
  space,
  close,
  task,
  directory,
  hear,
}: In & { title: string; task?: Task; directory?: string; hear(said: Told): void }) {
  const back = useLocation({ select: (l) => l.href })
  const frame = useRef<HTMLIFrameElement>(null)
  // It stays where it began, whatever is chosen meanwhile.
  const [src] = useState(() => hrefOfSpace(spaceId, { task, directory }))
  return (
    <>
      <Head title={title} space={space} close={close}>
        <FrameTools frame={frame} tab={hrefOfSpace(spaceId, { task, back, take: true })} />
      </Head>
      <TerminalFrame frame={frame} src={src} title={title} hear={hear} />
    </>
  )
}
