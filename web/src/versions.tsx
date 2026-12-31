import type { Timestamp } from "@bufbuild/protobuf/wkt"
import { Code, ConnectError } from "@connectrpc/connect"
import { useMutation } from "@tanstack/react-query"
import { type ReactNode, useState } from "react"

import { Fold } from "@/fold"
import { Actions, Why } from "@/models"
import { Options } from "@/options"
import { m } from "@/paraglide/messages"
import { type TextPiece, TextPiece_Kind as Kind } from "@rpc/letterati/v1/agents_pb"
import { Button } from "@/ui/button"

export interface Version {
  version: number
  /** The earlier one it was taken from; 0 for none. */
  restoredVersion: number
  at?: Timestamp
}

export type View = "compared" | "whole"

/** What something has been, the newest first, with a way back to each. */
export function Versions<V extends Version>({
  versions,
  by,
  same,
  restore,
  why,
  compares = true,
  children,
}: {
  versions: V[]
  /** Which one it is, and whose. */
  by(version: V): string
  /** Whether an earlier one is what there is now, so that nothing leads back to it. */
  same(version: V): boolean
  /** Goes back to one. That is a version of its own, so nothing is lost by it. */
  restore(version: V): Promise<unknown>
  /** What an error means that only the caller knows. */
  why?(code: Code): string | undefined
  /** Whether it can show what has changed since. */
  compares?: boolean
  /** One of them, compared with the latest or as it stands. */
  children(version: V, view: View): ReactNode
}) {
  return (
    <div className="pl-6 max-md:pl-3">
      {versions.map((v, i) => (
        <Fold
          key={v.version}
          label={by(v)}
          note={v.restoredVersion ? m.version_restored({ version: v.restoredVersion }) : undefined}
          at={v.at}
        >
          {i === 0 || same(v) ? (
            <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-4.5 py-3.5">
              {i > 0 && <p className="ui text-muted-foreground">{m.version_same()}</p>}
              {children(v, "whole")}
            </div>
          ) : (
            <Earlier restore={() => restore(v)} why={why} compares={compares}>
              {(view) => children(v, view)}
            </Earlier>
          )}
        </Fold>
      ))}
    </div>
  )
}

function Earlier({
  restore,
  why,
  compares,
  children,
}: {
  restore(): Promise<unknown>
  why?(code: Code): string | undefined
  compares: boolean
  children(view: View): ReactNode
}) {
  const [view, setView] = useState<View>(compares ? "compared" : "whole")
  const back = useMutation({ mutationFn: restore })
  const code = back.error && ConnectError.from(back.error).code
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3.5 px-4.5 py-3.5">
      {compares && (
        <Options<View>
          label={m.version_view()}
          value={view}
          options={[
            ["compared", m.version_compared()],
            ["whole", m.version_whole()],
          ]}
          onChange={setView}
        />
      )}
      {children(view)}
      {code && (
        <Why
          reason={{
            text: why?.(code) ?? (code === Code.Aborted ? m.version_moved : m.models_failed)(),
          }}
        />
      )}
      <Actions>
        <Button
          variant="outline"
          className="max-md:h-11"
          disabled={back.isPending}
          onClick={() => back.mutate()}
        >
          {m.version_restore()}
        </Button>
      </Actions>
    </div>
  )
}

/** How much of what is the same is left on each side of a change. */
const around = 80

/** Two texts at once: what is only in the earlier one is struck out, and what is only in
 * the later one is marked. Of long parts that are the same only the ends are shown. */
export const Compared = ({
  pieces,
  lines = false,
}: {
  pieces: Pick<TextPiece, "kind" | "text">[]
  /** They are lists more than prose: what took the place of a line stands below it. */
  lines?: boolean
}) => (
  <p className="whitespace-pre-wrap">
    {pieces.map(({ kind, text }, i) => {
      // oxlint-disable react/no-array-index-key -- they never change places
      if (kind === Kind.REMOVED)
        return (
          <del key={i} className="bg-removed/10 text-removed">
            {/* What took its place goes on where it stood, and not in a paragraph below. */}
            {pieces[i + 1]?.kind !== Kind.ADDED
              ? text
              : lines && (i === 0 || pieces[i - 1]!.text.endsWith("\n"))
                ? `${text.trimEnd()}\n`
                : text.trimEnd()}
          </del>
        )
      if (kind === Kind.ADDED)
        return (
          <ins key={i} className="bg-added/10 text-added no-underline">
            {text}
          </ins>
        )
      return <span key={i}>{shortened(text, i > 0, i < pieces.length - 1)}</span>
      // oxlint-enable react/no-array-index-key
    })}
  </p>
)

function shortened(text: string, behind: boolean, before: boolean) {
  const all = Array.from(text)
  if (all.length <= 3 * around) return text
  const head = behind ? all.slice(0, around).join("") : ""
  const tail = before ? all.slice(-around).join("") : ""
  return `${head} ⋯ ${tail}`
}

/** What there is for one line that may be another one now. */
export const twoOf = (was: string, now: string) =>
  [
    { kind: Kind.REMOVED, text: was },
    { kind: Kind.ADDED, text: now },
  ].filter(({ text }) => text)
