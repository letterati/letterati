import { Logo } from "@letterati/react"
import { type SubmitEvent, useId, useRef, useState } from "react"

import { login } from "@/lib/core"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"

const reasons = {
  wrong: m.login_wrong,
  "too-many": m.login_too_many,
  failed: m.login_failed,
}

/** Anyone who has the address sees this page, so it says nothing about whose
 * it is. */
export function Login() {
  const id = useId()
  const field = useRef<HTMLInputElement>(null)
  const [code, setCode] = useState("")
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<keyof typeof reasons>()

  async function submit(event: SubmitEvent) {
    event.preventDefault()
    if (!code.trim()) return field.current?.focus()
    setBusy(true)
    const why = await login(code)
    // Logged in, the page is about to be replaced.
    if (!why) return
    setBusy(false)
    setFailure(why)
    field.current?.select()
  }

  return (
    <main className="grid min-h-dvh grid-cols-[minmax(0,24rem)] content-center justify-center p-6">
      <form onSubmit={(e) => void submit(e)} className="grid gap-7">
        <Logo kind="lockup" height={30} dot={false} />
        <h1 className="heading-2">{m.login_title()}</h1>
        <Field data-invalid={failure ? true : undefined}>
          <FieldLabel htmlFor={id}>{m.login_code()}</FieldLabel>
          <Input
            ref={field}
            id={id}
            value={code}
            onChange={(e) => {
              setCode(e.target.value)
              setFailure(undefined)
            }}
            aria-invalid={failure ? true : undefined}
            aria-describedby={`${id}-note`}
            // oxlint-disable-next-line jsx-a11y/no-autofocus -- the only thing to do here
            autoFocus
            autoComplete="one-time-code"
            autoCapitalize="characters"
            spellCheck={false}
            placeholder="XXXX-XXXX-XXXX"
            className="code uppercase max-md:h-11"
          />
          {failure && <FieldError>{reasons[failure]()}</FieldError>}
        </Field>
        <Button type="submit" disabled={busy} className="max-md:h-11">
          {m.login_submit()}
        </Button>
        <div className="grid gap-2">
          <FieldDescription id={`${id}-note`}>{m.login_how()}</FieldDescription>
          <code className="code bg-muted px-3 py-2">
            docker compose exec core letterati login-code
          </code>
        </div>
      </form>
    </main>
  )
}
