import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useMutation } from "@tanstack/react-query"
import { KeyRound } from "lucide-react"
import { useId, useRef } from "react"

import {
  add,
  api,
  explain,
  needsProof,
  prove,
  refresh,
  supported,
  usePasskeys,
} from "@/lib/passkeys"
import { when } from "@/lib/when"
import { CodeField, useCode } from "@/login-code"
import { Why } from "@/models"
import { Named } from "@/named"
import { Card, lineOf } from "@/page"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } from "@/ui/dialog"
import { FieldError, FieldSeparator } from "@/ui/field"
import {
  type ListPasskeysResponse,
  ListPasskeysResponse_Standing as Standing,
  type Passkey,
} from "@rpc/letterati/v1/auth_pb"

/** What is to be done: a passkey added, or this one deleted. */
interface Change {
  remove?: Passkey
}

/** The passkeys with which the user logs in. */
export function Passkeys() {
  const id = useId()
  const { data, error } = usePasskeys()
  const change = useMutation({
    mutationFn: async ({ remove }: Change) =>
      void (await (remove ? api.deletePasskey({ id: remove.id }) : add())),
    onSettled: refresh,
  })
  const works = data?.standing === Standing.READY && supported
  // It waits until that is proved, and is then done as if for the first time.
  const waiting = needsProof(change.error) ? change.variables : undefined
  const failed = change.error && !waiting && explain(change.error)
  return (
    <section aria-labelledby={id} className="grid grid-cols-[minmax(0,1fr)] gap-3">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h2 id={id} className="ui-strong">
          {m.passkeys_title()}
        </h2>
        <span className="remark text-muted-foreground">{m.passkeys_private()}</span>
      </div>
      {error && !data && <Why reason={{ text: m.passkeys_failed() }} />}
      {data && (
        <Card>
          {data.passkeys.map((one) => (
            <One
              key={one.id}
              passkey={one}
              busy={change.isPending}
              remove={() => change.mutate({ remove: one })}
            />
          ))}
          <div className={lineOf}>
            {works ? (
              <>
                <span className="text-muted-foreground">
                  {data.passkeys.length === 0 && m.passkeys_none()}
                </span>
                <Button
                  variant="outline"
                  className="max-md:h-11"
                  disabled={change.isPending}
                  onClick={() => change.mutate({})}
                >
                  <KeyRound />
                  {m.passkeys_add()}
                </Button>
              </>
            ) : (
              <Missing of={data} />
            )}
          </div>
        </Card>
      )}
      {failed && <Why reason={{ text: failed }} />}
      {waiting && (
        <Proof
          remove={waiting.remove}
          passkey={works && data.passkeys.some((p) => p.usable)}
          go={() => change.mutate(waiting)}
          close={change.reset}
        />
      )}
    </section>
  )
}

/** Why none can be added here. */
function Missing({ of: { standing, publicUrl } }: { of: ListPasskeysResponse }) {
  if (standing === Standing.ELSEWHERE)
    return (
      <p className="py-1 text-pretty text-muted-foreground">
        {m.passkeys_elsewhere()}
        <a
          href={`${publicUrl}/settings`}
          className="block wrap-anywhere text-primary underline underline-offset-3 max-md:py-3"
        >
          {publicUrl}
        </a>
      </p>
    )
  const why = {
    [Standing.UNSPECIFIED]: m.passkeys_unsupported,
    [Standing.READY]: m.passkeys_unsupported,
    [Standing.NO_PUBLIC_URL]: m.passkeys_no_url,
    [Standing.UNSUITABLE_PUBLIC_URL]: m.passkeys_unsuitable_url,
  }[standing]
  return <p className="py-1 text-pretty text-muted-foreground">{why()}</p>
}

function One({
  passkey: { id, name, host, usable, createdAt, lastUsedAt },
  busy,
  remove,
}: {
  passkey: Passkey
  busy: boolean
  remove(): void
}) {
  return (
    <Named
      name={name}
      about={[
        ...(usable ? [] : [m.passkey_for({ host })]),
        m.passkey_added({ time: when(timestampMs(createdAt!)) }),
        lastUsedAt ? m.passkey_used({ time: when(timestampMs(lastUsedAt)) }) : m.passkey_unused(),
      ]}
      label={m.passkey_name()}
      ask={m.passkey_delete_ask({ name })}
      busy={busy}
      rename={async (to) => {
        await api.renamePasskey({ id, name: to })
        await refresh()
      }}
      remove={remove}
    />
  )
}

/** Has the user prove that it is still them, with a passkey or a new code. Deleting then
 * goes on by itself. Adding takes one more press: Safari makes a passkey only right after
 * one. */
function Proof({
  remove,
  passkey,
  go,
  close,
}: {
  remove?: Passkey
  passkey: boolean
  go(): void
  close(): void
}) {
  const after = remove && go
  const first = useRef<HTMLButtonElement>(null)
  const byPasskey = useMutation({ mutationFn: prove, onSuccess: after })
  const code = useCode(async (text) => {
    await api.proveByCode({ code: text })
    after?.()
  })
  const proved = !remove && (byPasskey.isSuccess || code.done)
  const why = remove ? m.proof_to_delete({ name: remove.name }) : m.proof_to_add()
  const waits = byPasskey.isPending || code.busy
  const cancel = (
    <Button type="button" variant="outline" className="max-md:h-11" onClick={close}>
      {m.forward_leave()}
    </Button>
  )
  return (
    <Dialog open onOpenChange={(open) => !open && close()}>
      <DialogContent showCloseButton={false} initialFocus={passkey ? first : undefined}>
        <DialogTitle className="ui-strong">{proved ? m.proof_done() : m.proof_title()}</DialogTitle>
        <DialogDescription className="ui text-pretty wrap-anywhere text-muted-foreground">
          {proved ? m.proof_go_on() : why}
        </DialogDescription>
        {proved ? (
          <DialogFooter>
            {cancel}
            <Button
              className="max-md:h-11"
              // oxlint-disable-next-line jsx-a11y/no-autofocus -- what one came for
              autoFocus
              onClick={go}
            >
              {m.passkeys_add()}
            </Button>
          </DialogFooter>
        ) : (
          <>
            {passkey && (
              <>
                <Button
                  ref={first}
                  className="max-md:h-11"
                  disabled={waits}
                  onClick={() => {
                    code.forget()
                    byPasskey.mutate()
                  }}
                >
                  <KeyRound />
                  {m.proof_by_passkey()}
                </Button>
                {byPasskey.error && <FieldError>{explain(byPasskey.error)}</FieldError>}
                <FieldSeparator className="*:data-[slot=field-separator-content]:bg-popover">
                  {m.proof_or()}
                </FieldSeparator>
              </>
            )}
            <form
              className="grid gap-4"
              onSubmit={(event) => {
                byPasskey.reset()
                code.submit(event)
              }}
            >
              <CodeField of={code} label={m.proof_code()} how={m.proof_how()} focus={!passkey} />
              <DialogFooter>
                {cancel}
                <Button
                  type="submit"
                  variant={passkey ? "outline" : "default"}
                  className="max-md:h-11"
                  disabled={waits}
                >
                  {m.proof_submit()}
                </Button>
              </DialogFooter>
            </form>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
