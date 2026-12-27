import { Logo } from "@letterati/react"
import { useMutation } from "@tanstack/react-query"
import { KeyRound } from "lucide-react"
import { useState } from "react"

import { login } from "@/lib/core"
import { explain, logIn, useLoginByPasskey } from "@/lib/passkeys"
import { CodeField, useCode } from "@/login-code"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import { FieldError } from "@/ui/field"

/** Anyone who has the address sees this page, so it says nothing about whose
 * it is, but for whether there is a passkey. */
export function Login() {
  const byPasskey = useLoginByPasskey()
  const [withCode, setWithCode] = useState(false)
  const code = useCode(login)
  const passkey = useMutation({ mutationFn: logIn })
  // Logged in, the page is about to be replaced.
  const busy = code.busy || code.done || passkey.isPending || passkey.isSuccess

  return (
    <main className="grid min-h-dvh grid-cols-[minmax(0,24rem)] content-center justify-center p-6">
      <div className="grid gap-7">
        <Logo kind="lockup" height={30} dot={false} />
        <h1 className="heading-2">{m.login_title()}</h1>
        {byPasskey && (
          <div className="grid gap-3">
            <Button
              className="max-md:h-11"
              disabled={busy}
              onClick={() => {
                code.forget()
                passkey.mutate()
              }}
            >
              <KeyRound />
              {m.login_by_passkey()}
            </Button>
            {passkey.error && <FieldError>{explain(passkey.error)}</FieldError>}
            {!withCode && (
              <Button
                variant="ghost"
                className="max-md:h-11"
                disabled={busy}
                onClick={() => setWithCode(true)}
              >
                {m.login_by_code()}
              </Button>
            )}
          </div>
        )}
        {(withCode || byPasskey === false) && (
          <form
            onSubmit={(event) => {
              passkey.reset()
              code.submit(event)
            }}
            className="grid gap-7"
          >
            <CodeField of={code} label={m.login_code()} how={m.login_how()} focus>
              <Button
                type="submit"
                variant={byPasskey ? "outline" : "default"}
                disabled={busy}
                className="max-md:h-11"
              >
                {m.login_submit()}
              </Button>
            </CodeField>
          </form>
        )}
      </div>
    </main>
  )
}
