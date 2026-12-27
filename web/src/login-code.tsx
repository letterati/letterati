import { Code, ConnectError } from "@connectrpc/connect"
import { useMutation } from "@tanstack/react-query"
import { type ReactNode, type SubmitEvent, useId, useRef, useState } from "react"

import { m } from "@/paraglide/messages"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"

function explain(error: unknown) {
  const { code } = ConnectError.from(error)
  if (code === Code.InvalidArgument) return m.login_wrong()
  return code === Code.ResourceExhausted ? m.login_too_many() : m.login_failed()
}

/** A one-time code that is asked for, and what is done with it. */
export function useCode(use: (code: string) => Promise<unknown>) {
  const field = useRef<HTMLInputElement>(null)
  const [code, setCode] = useState("")
  const using = useMutation({ mutationFn: use, onError: () => field.current?.select() })
  return {
    field,
    code,
    write(next: string) {
      setCode(next)
      using.reset()
    },
    submit(event: SubmitEvent) {
      event.preventDefault()
      if (code.trim()) using.mutate(code)
      else field.current?.focus()
    },
    /** Takes back what was said of the last one. */
    forget: using.reset,
    busy: using.isPending,
    done: using.isSuccess,
    failure: using.error && explain(using.error),
  }
}

/** The field for it, with where to get one. */
export function CodeField({
  of: { field, code, write, failure },
  label,
  how,
  focus,
  children,
}: {
  of: ReturnType<typeof useCode>
  label: string
  how: string
  focus: boolean
  /** What stands between the two. */
  children?: ReactNode
}) {
  const id = useId()
  return (
    <>
      <Field data-invalid={failure ? true : undefined}>
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        <Input
          ref={field}
          id={id}
          value={code}
          onChange={(e) => write(e.target.value)}
          aria-invalid={failure ? true : undefined}
          aria-describedby={`${id}-note`}
          // oxlint-disable-next-line jsx-a11y/no-autofocus -- the only thing to do here
          autoFocus={focus}
          autoComplete="one-time-code"
          autoCapitalize="characters"
          spellCheck={false}
          placeholder="XXXX-XXXX-XXXX"
          className="code uppercase max-md:h-11"
        />
        {failure && <FieldError>{failure}</FieldError>}
      </Field>
      {children}
      <div className="grid gap-2">
        <FieldDescription id={`${id}-note`}>{how}</FieldDescription>
        <code className="code bg-muted px-3 py-2">
          docker compose exec core letterati login-code
        </code>
      </div>
    </>
  )
}
