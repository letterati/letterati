import { Request } from "@letterati/react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { cn } from "cn"
import { useState } from "react"

import { api } from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { plain } from "@/lib/plain"
import { Why } from "@/models"
import { Note } from "@/note"
import { m } from "@/paraglide/messages"
import { Besides, Missing, type Room as Place, Wanted } from "@/turn"
import {
  AnswerRequest_Verdict as Verdict,
  type CodingRequest,
  CodingStep_Kind as Kind,
} from "@rpc/letterati/v1/coding_agents_pb"
import { Button } from "@/ui/button"
import { Input } from "@/ui/input"

/** What waits for the user, one at a time. */
export function Asks({
  who,
  request,
  more,
  place,
}: {
  who: Person
  request: CodingRequest
  /** How many wait behind it. */
  more: number
  place: Place
}) {
  const { id, step } = request
  // Of a long one only the beginning is told. Nobody can approve what they
  // have not been shown, so the rest is asked for first.
  const rest = useQuery({
    queryKey: ["coding", "request", id],
    queryFn: async ({ signal }) => (await api.getStep({ id: step }, { signal })).step?.request,
    enabled: !!step,
    staleTime: Infinity,
  })
  const all = step ? rest.data : request
  const { kind, files, name, input, cut } = all ?? request
  // For all of the room one approves only what one has seen whole.
  const scope = cut ? "" : (all ?? request).scope
  const [refusing, setRefusing] = useState(false)
  const [reason, setReason] = useState("")
  const answer = useMutation({
    mutationFn: (verdict: Verdict) =>
      api.answer({ requestId: id, verdict, reason: verdict === Verdict.DENY ? reason.trim() : "" }),
  })
  // It goes when the core tells that it is decided.
  const decide = (verdict: Verdict) => {
    if (!answer.isPending && !answer.isSuccess) answer.mutate(verdict)
  }
  const ask =
    kind === Kind.COMMAND
      ? m.ask_command()
      : kind === Kind.EDIT
        ? m.ask_files({ count: files.length })
        : m.ask_tool({ name: plain(name) })
  const refuse = () => decide(Verdict.DENY)
  if (!all)
    return (
      <Note text={rest.error ? m.step_failed_load() : m.ask_loading()}>
        {rest.error && (
          <Button variant="outline" className="max-md:h-11" onClick={() => void rest.refetch()}>
            {m.first_again()}
          </Button>
        )}
      </Note>
    )
  return (
    <div className="mb-3">
      <Request
        who={who.name}
        ask={
          <>
            {ask}
            {more > 0 && (
              <span className="label ml-3 text-muted-foreground">
                {m.ask_more({ count: more })}
              </span>
            )}
          </>
        }
        primary={refusing ? m.ask_refuse() : m.ask_approve()}
        secondary={!refusing && scope ? m.ask_approve_room() : undefined}
        decline={refusing ? m.ask_back() : m.ask_refuse()}
        onAllow={refusing ? refuse : () => decide(Verdict.APPROVE)}
        onEdit={() => decide(Verdict.APPROVE_ROOM)}
        onDecline={() => setRefusing(!refusing)}
      >
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 text-foreground">
          <Missing request={all} />
          {/* However long it is, the buttons stay on the page. */}
          <div
            className={cn(
              "grid grid-cols-[minmax(0,1fr)] gap-3 overflow-y-auto",
              input && kind !== Kind.TOOL ? "max-h-[24dvh]" : "max-h-[40dvh]",
            )}
          >
            <Wanted request={all} room={place} />
          </div>
          {/* Never below the end of a long command, where nobody would see it. */}
          <div className="max-h-[14dvh] overflow-y-auto empty:hidden">
            <Besides request={all} />
          </div>
          {scope && !refusing && (
            // Some allow the very command and no more. It is not told twice: it may
            // be longer than the screen.
            <p className="label max-h-[10dvh] overflow-y-auto wrap-anywhere text-muted-foreground">
              {kind === Kind.COMMAND && scope === (all ?? request).command
                ? m.ask_scope_same()
                : m.ask_scope({ scope: plain(scope) })}
            </p>
          )}
          {refusing && <Reason value={reason} set={setReason} send={refuse} />}
          {answer.error && <Why reason={{ text: m.models_failed() }} />}
        </div>
      </Request>
    </div>
  )
}

function Reason({ value, set, send }: { value: string; set(value: string): void; send(): void }) {
  return (
    <label className="grid gap-1.5">
      <span className="label">{m.ask_reason()}</span>
      <Input
        // oxlint-disable-next-line jsx-a11y/no-autofocus -- one has just asked for it
        autoFocus
        value={value}
        autoComplete="off"
        className="max-md:h-11"
        onChange={(e) => set(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.nativeEvent.isComposing) send()
        }}
      />
    </label>
  )
}
