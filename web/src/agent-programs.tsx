import { cn } from "cn"
import { ChevronDown, RefreshCw } from "lucide-react"
import { useId, useState } from "react"

import { ReadAt, Tool } from "@/aside-work"
import { called, lowOf, why, windowOf, Windows } from "@/coding-quota"
import { SignInButton, SignInCode, useSignIn } from "@/coding-sign-in"
import { Command } from "@/command"
import { nameOf, usePrograms, useProgramsAgain, vendors } from "@/lib/coding"
import { plain } from "@/lib/plain"
import { inShort, leftOf, useAccountAt, useAccountAtAgain } from "@/lib/quota"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import {
  type CodingProgram,
  type CodingQuota,
  CodingUnknown as Unknown,
  CodingVendor,
} from "@rpc/letterati/v1/coding_agents_pb"
import type { Space } from "@rpc/letterati/v1/spaces_pb"

/** What is drawn on a small button stands where the line ends, and not the button. */
const edge = "-mr-1.5 max-md:-mr-3.5 pointer-coarse:-mr-3.5"

/** How the coding agents stand in a Space that is connected, what is left of their quotas,
 * and signing in with them. */
export function Programs({ space }: { space: Space }) {
  const id = useId()
  const { data, error } = usePrograms(space.id)
  const again = useProgramsAgain(space.id)
  return (
    <section aria-labelledby={id} className="grid grid-cols-[minmax(0,1fr)] gap-1">
      <div className="flex min-h-7 items-center justify-between gap-3 text-muted-foreground">
        <h3 id={id} className="caption">
          {m.coding_programs()}
        </h3>
        {(data || error) && (
          <span className={edge}>
            <Tool
              label={m.coding_look_again()}
              disabled={again.isPending}
              onClick={() => again.mutate()}
            >
              <RefreshCw />
            </Tool>
          </span>
        )}
      </div>
      {data ? (
        // As wide as what a row shows under the pointer, with the words below the title.
        <ul className="-mx-2 border-t">
          {data.map((p) => (
            <One key={p.standing!.vendor} space={space} program={p} />
          ))}
        </ul>
      ) : error ? (
        <Why reason={{ text: m.coding_programs_failed() }} />
      ) : (
        <output className="ui text-muted-foreground">{m.coding_programs_looking()}</output>
      )}
    </section>
  )
}

function One({ space, program }: { space: Space; program: CodingProgram }) {
  const { vendor, installed, signedIn, installCommand, failure } = program.standing!
  const { name, mark } = vendors[nameOf(vendor)]!
  const id = useId()
  const [open, setOpen] = useState(false)
  // Pi has no account of its own that could be asked for.
  const asks = installed && signedIn && vendor !== CodingVendor.PI
  const { data, error, isPending } = useAccountAt(space.id, vendor, asks)
  const again = useAccountAtAgain(space.id, vendor)
  const signIn = useSignIn(space.id, vendor)
  const { account, unknown = Unknown.UNSPECIFIED } = data ?? {}
  const { quotas = [], plan = "", byUse = false, at } = account ?? {}
  const refused = unknown === Unknown.SIGNED_OUT
  const out = installed && !failure && (!signedIn || refused)
  const detail = !!failure || !installed || quotas.length > 0
  const shows = detail && open
  const line = (
    <>
      <span className="size-4 shrink-0 text-muted-foreground *:size-full">{mark}</span>
      <span className="shrink-0">{name}</span>
      <span className="caption min-w-0 flex-1 truncate text-right text-muted-foreground">
        {failure ? (
          m.coding_state_unclear()
        ) : !installed ? (
          m.coding_state_missing()
        ) : out ? (
          <span className="text-stuck">
            {vendor === CodingVendor.PI ? m.coding_state_no_models() : m.coding_state_out()}
          </span>
        ) : quotas.length > 0 ? (
          <Short quotas={quotas} />
        ) : byUse ? (
          m.quota_by_use()
        ) : asks && isPending ? (
          m.quota_looking()
        ) : asks && (error || (unknown !== Unknown.UNSPECIFIED && unknown !== Unknown.NO_WAY)) ? (
          (why[unknown] ?? m.quota_failed)()
        ) : (
          m.coding_state_in()
        )}
      </span>
    </>
  )
  const row = "ui flex min-h-10 min-w-0 flex-1 items-center gap-2 px-2 max-md:min-h-11"
  return (
    <li aria-label={name} className="grid grid-cols-[minmax(0,1fr)] border-b">
      <div className="flex">
        {detail ? (
          <button
            type="button"
            aria-expanded={open}
            aria-controls={shows ? id : undefined}
            className={cn(
              row,
              "text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset",
            )}
            onClick={() => setOpen(!open)}
          >
            {line}
            <ChevronDown
              className={cn("size-4 shrink-0 text-muted-foreground", open && "rotate-180")}
            />
          </button>
        ) : (
          <div className={row}>{line}</div>
        )}
        {out && (
          <div className="flex items-center py-1 pr-2 pl-1 empty:hidden">
            <SignInButton of={signIn} />
          </div>
        )}
      </div>
      {out && (
        <div className="px-2 py-2 empty:hidden">
          <SignInCode of={signIn} />
        </div>
      )}
      {shows && (
        <div id={id} className="grid grid-cols-[minmax(0,1fr)] gap-3 px-2 pt-1 pb-3">
          {failure ? (
            <Why
              reason={{
                text: m.coding_unclear({ name, space: space.place!.name }),
                detail: plain(failure),
              }}
            />
          ) : !installed ? (
            <Install space={space} command={installCommand} />
          ) : (
            <>
              <div className="flex items-center gap-2 text-muted-foreground">
                <span className="caption min-w-0 flex-1 truncate">
                  {plan ? m.quota_title_plan({ plan: called(plan) }) : m.quota_title()}
                </span>
                {at && <ReadAt at={at} />}
                <span className={edge}>
                  <Tool
                    label={m.quota_read_again()}
                    disabled={again.isPending}
                    onClick={() => again.mutate()}
                  >
                    <RefreshCw />
                  </Tool>
                </span>
              </div>
              {(again.error || unknown !== Unknown.UNSPECIFIED) && (
                <output className="remark text-pretty text-muted-foreground">
                  {(why[unknown] ?? m.quota_failed)()}
                </output>
              )}
              <Windows quotas={quotas} />
            </>
          )}
        </div>
      )}
    </li>
  )
}

/** The command that installs one, and where to run it. */
function Install({ space, command }: { space: Space; command: string }) {
  return (
    <>
      <p className="ui text-pretty">
        {space.container
          ? m.coding_run_host()
          : space.kibotos
            ? m.coding_run_kibo()
            : m.coding_step_install({ space: space.place!.name })}
      </p>
      <Command>{command}</Command>
    </>
  )
}

/** A quota in one line. */
const Short = ({ quotas }: { quotas: CodingQuota[] }) =>
  inShort(quotas).map((q, i) => {
    const left = leftOf(q)
    const low = lowOf(left)
    return (
      <span key={`${q.group} ${q.minutes}`}>
        {i > 0 && " · "}
        <span
          className={cn(
            "tabular-nums",
            low === "stuck" && "text-stuck",
            low === "caution" && "text-caution",
          )}
        >
          {m.quota_brief({ what: q.group.replace(/ models$/i, "") || windowOf(q), left })}
        </span>
      </span>
    )
  })
