import { useMutation } from "@tanstack/react-query"
import { cn } from "cn"
import { Check, Eye, EyeOff, FileKey, Paperclip, SquareTerminal, X } from "lucide-react"
import { type ReactNode, useEffect, useId, useRef, useState } from "react"

import {
  type SecretProblem,
  SecretProblem_Kind as Problem,
  type SecretRequest,
  SecretRequest_State as State,
} from "@rpc/letterati/v1/secrets_pb"

import { sized } from "@/lib/files"
import { locale } from "@/lib/look"
import { fromHome } from "@/lib/path"
import { plain } from "@/lib/plain"
import { api, biggest, isOver, sight, told, useWaiting } from "@/lib/secrets"
import { useSpaces } from "@/lib/spaces"
import { Outside } from "@/models"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import { Field, FieldLabel } from "@/ui/field"
import { Input } from "@/ui/input"

/** What the user enters for one of them. It is in the memory of this page alone, and gone once
 * the page is. */
interface Value {
  text: string
  /** A file, or several lines that were pasted: a field of one line would lose where they end. */
  whole?: { name: string; size: number; bytes: Uint8Array<ArrayBuffer> }
}

const nothing: Value = { text: "" }
const bytesOf = ({ text, whole }: Value) => whole?.bytes ?? new TextEncoder().encode(text)
const isEmpty = ({ text, whole }: Value) => !whole && text.trim() === ""

const namesOf = ({ secrets }: SecretRequest) =>
  secrets.map(({ name }) => plain(name)).join(m.list_separator())

/** What an agent or a coding agent asks the user for and no model may see: where it is to be
 * entered, and once that is over, what became of it. */
export function Secret({
  of,
  name,
  className,
}: {
  of: SecretRequest
  /** Who asks. */
  name: string
  className?: string
}) {
  return (
    <div data-secret={of.id} className={className}>
      {isOver(of) ? <Over of={of} name={name} /> : <Enter of={of} name={name} />}
    </div>
  )
}

function Over({ of, name }: { of: SecretRequest; name: string }) {
  const names = namesOf(of)
  function what(): { icon: ReactNode; text: string; where?: ReactNode } {
    if (of.state === State.DECLINED) return { icon: <X />, text: m.secret_declined({ names }) }
    if (of.state === State.WITHDRAWN)
      return { icon: <X />, text: m.secret_withdrawn({ name, names }) }
    if (of.command)
      return {
        icon: <SquareTerminal />,
        text: m.secret_taken({ names }),
        where: plain(of.space),
      }
    return {
      icon: <Check className="text-done" />,
      text: m.secret_written({ names }),
      where: <Paths of={of} />,
    }
  }
  const { icon, text, where } = what()
  return (
    <p className="label flex min-h-6 items-baseline gap-2 text-muted-foreground">
      <span className="self-start pt-0.5 [&_svg]:size-4">{icon}</span>
      <span className="min-w-0 wrap-anywhere">
        {text}
        {where && <> · {where}</>}
      </span>
    </p>
  )
}

/** A path on the machine of a Space, as the user writes it. */
function usePath(space: string) {
  const user = useSpaces().data?.spaces.find(({ place }) => place?.name === space)?.place?.user
  return (path: string) => plain(fromHome(path, user))
}

/** The files it goes into, with the Space before the first, or those at some places alone. */
function Paths({ of: { space, secrets }, only }: { of: SecretRequest; only?: number[] }) {
  const short = usePath(space)
  const shown = only ? only.flatMap((at) => secrets[at] ?? []) : secrets
  return shown.map(({ path }, at) => (
    <span key={path}>
      {at > 0 && m.list_separator()}
      <span className="code">
        {at === 0 && `${plain(space)}:`}
        {short(path)}
      </span>
    </span>
  ))
}

/** A sentence with something in it that is no text. */
function around(sentence: (within: string) => string, within: ReactNode) {
  const [before, after] = sentence("\u0000").split("\u0000")
  return (
    <>
      {before}
      {within}
      {after}
    </>
  )
}

function Enter({ of, name }: { of: SecretRequest; name: string }) {
  const { id, secrets, command, directory, url, state, reachable, problem } = of
  const [values, setValues] = useState<Value[]>(() => secrets.map(() => nothing))
  const space = plain(of.space)
  const short = usePath(of.space)
  const there = problem?.kind === Problem.FILE_THERE
  const replace = of.replace || there
  const submit = useMutation({
    mutationFn: () => api.provideSecret({ id, values: values.map(bytesOf), replace }),
    onSuccess({ request }) {
      if (!request) return
      // A command has had it, and another try takes another one.
      if (command && (!request.problem || request.problem.kind === Problem.FAILED))
        setValues(secrets.map(() => nothing))
      told(request)
    },
  })
  const decline = useMutation({ mutationFn: () => api.declineSecret({ id }) })
  const running = state === State.RUNNING
  const busy = submit.isPending || state !== State.OPEN
  const away = !reachable && !busy
  const ready = !busy && !away && !decline.isPending && !values.some(isEmpty)
  const box = useSight(id)
  const act = command ? m.secret_submit() : replace ? m.secret_replace() : m.secret_write()
  const doing = running ? m.secret_running() : command ? m.secret_submitting() : m.secret_writing()
  const wrong = away
    ? m.secret_away({ space })
    : busy
      ? undefined
      : submit.error || decline.error
        ? m.models_failed()
        : problem && <Wrong of={of} problem={problem} name={name} />
  return (
    <section ref={box} aria-label={m.secret_asks({ name, names: namesOf(of) })}>
      <form
        autoComplete="off"
        className="grid w-130 max-w-full grid-cols-[minmax(0,1fr)] gap-3 border bg-card px-4 pt-3 pb-3.5"
        onSubmit={(event) => {
          event.preventDefault()
          if (ready) submit.mutate()
        }}
      >
        {secrets.map((one, at) => (
          <Entry
            // oxlint-disable-next-line react/no-array-index-key -- two may be called the same, and they stay as they are
            key={at}
            name={plain(one.name)}
            page={at === 0 ? url : ""}
            value={values[at]!}
            set={(value) => setValues((now) => now.with(at, value))}
            files={!command}
            given={running}
            disabled={busy || away}
          />
        ))}
        <div className="grid grid-cols-[minmax(0,1fr)] gap-1.5">
          <p className="remark wrap-anywhere text-muted-foreground">
            {command
              ? directory && short(directory) !== "~"
                ? m.secret_command_in({ space, directory: short(directory) })
                : m.secret_command({ space })
              : around(
                  (path) => (of.replace ? m.secret_file_replace : m.secret_file)({ path }),
                  <span className="text-foreground">
                    <Paths of={of} />
                  </span>,
                )}
          </p>
          {command && (
            // As long as it is: one that has to be scrolled could hide how it ends.
            <pre className="code bg-muted px-2.5 py-1.5 wrap-anywhere whitespace-pre-wrap">
              {plain(command)}
            </pre>
          )}
          {wrong && (
            <div role="alert" className="remark wrap-anywhere text-stuck">
              {wrong}
            </div>
          )}
        </div>
        <div className="flex gap-2">
          <Button type="submit" className="max-md:h-11 max-md:px-4" disabled={!ready}>
            {busy ? doing : act}
          </Button>
          {(!busy || running) && (
            <Button
              type="button"
              variant="ghost"
              className="max-md:h-11"
              disabled={decline.isPending}
              onClick={() => decline.mutate()}
            >
              {m.ask_refuse()}
            </Button>
          )}
        </div>
      </form>
    </section>
  )
}

/** Why it came to nothing the last time. */
function Wrong({
  of,
  problem: { kind, of: at, reason, exitCode, output },
  name,
}: {
  of: SecretRequest
  problem: SecretProblem
  name: string
}) {
  const { command } = of
  const space = plain(of.space)
  const path = (
    <span className="text-foreground">
      <Paths of={of} only={at} />
    </span>
  )
  switch (kind) {
    case Problem.NOT_CONNECTED:
      return m.secret_not_connected({ space })
    case Problem.NO_SPACE:
      return m.secret_no_space({ name, space })
    case Problem.FILE_THERE:
      return around((within) => m.secret_there({ path: within }), path)
    case Problem.REFUSED:
      return command
        ? m.secret_command_refused({ reason })
        : around((within) => m.secret_refused({ path: within, reason }), path)
    case Problem.FAILED: {
      const printed = output.trim()
      if (printed && !printed.includes("\n")) return m.secret_failed({ output: printed })
      return (
        <>
          {m.secret_failed_code({ code: exitCode })}
          {printed && (
            <pre className="code mt-1.5 max-h-40 overflow-y-auto bg-muted px-2.5 py-1.5 wrap-anywhere whitespace-pre-wrap text-foreground">
              {printed}
            </pre>
          )}
        </>
      )
    }
    default:
      return command ? m.secret_unsure_command() : m.secret_unsure_file()
  }
}

/** Where one of them is entered. */
function Entry({
  name,
  page,
  value: { text, whole },
  set,
  files,
  given,
  disabled,
}: {
  name: string
  /** Where one gets it. */
  page: string
  value: Value
  set(value: Value): void
  /** Whether it may be a file. */
  files: boolean
  /** A command has it already. */
  given: boolean
  disabled: boolean
}) {
  const id = useId()
  const [shown, setShown] = useState(false)
  const [wrong, setWrong] = useState("")
  const chooser = useRef<HTMLInputElement>(null)
  const big = () => setWrong(m.files_big({ size: sized(biggest, locale.get()) }))
  function enter(next: Value) {
    setWrong("")
    set(next)
  }
  async function take(file: File | undefined) {
    if (!file) return
    if (file.size > biggest) return big()
    try {
      const bytes = new Uint8Array(await file.arrayBuffer())
      enter({ text: "", whole: { name: file.name, size: bytes.length, bytes } })
    } catch {
      setWrong(m.secret_unreadable()) // such as a folder
    }
  }
  const tool = "max-md:size-11"
  return (
    <Field
      // Anywhere else on the page a file would go along with what one says, which is read.
      onDragOver={(event) => {
        if (event.dataTransfer.types.includes("Files")) event.preventDefault()
      }}
      onDrop={(event) => {
        if (!event.dataTransfer.types.includes("Files")) return
        event.preventDefault()
        if (files && !disabled) void take(event.dataTransfer.files[0])
      }}
    >
      <div className="flex items-baseline justify-between gap-4">
        <FieldLabel htmlFor={id} className="wrap-anywhere">
          {name}
        </FieldLabel>
        {page && (
          <span className="shrink-0">
            <Outside href={page}>{m.key_get()}</Outside>
          </span>
        )}
      </div>
      {whole ? (
        <div className="flex h-8 items-center gap-2 border border-input pl-2.5 text-muted-foreground max-md:h-11">
          <FileKey className="size-4 shrink-0" />
          <output className="ui min-w-0 flex-1 truncate text-foreground">{whole.name}</output>
          <span className="caption shrink-0">{sized(whole.size, locale.get())}</span>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            className={cn(tool, "mr-0.5")}
            aria-label={m.secret_clear({ name })}
            disabled={disabled}
            onClick={() => enter(nothing)}
          >
            <X />
          </Button>
        </div>
      ) : (
        <div className="relative">
          <Input
            id={id}
            type={shown ? "text" : "password"}
            autoComplete="off"
            autoCapitalize="off"
            autoCorrect="off"
            spellCheck={false}
            value={text}
            placeholder={given ? "••••••••" : undefined}
            disabled={disabled}
            aria-invalid={!!wrong}
            className={cn("code max-md:h-11", files ? "pr-17 max-md:pr-23" : "pr-10 max-md:pr-12")}
            onChange={(event) => enter({ text: event.target.value })}
            onPaste={(event) => {
              const pasted = event.clipboardData.getData("text/plain")
              const file = event.clipboardData.files[0]
              if (!pasted && file && files) {
                event.preventDefault()
                return void take(file)
              }
              const lines = pasted.trim().split(/\r\n|\r|\n/).length
              if (lines === 1) return
              event.preventDefault()
              const bytes = new TextEncoder().encode(pasted)
              if (bytes.length > biggest) return big()
              enter({
                text: "",
                whole: { name: m.secret_lines({ count: lines }), size: bytes.length, bytes },
              })
            }}
          />
          <div className="absolute inset-y-0 right-0.5 flex items-center text-muted-foreground">
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className={tool}
              aria-label={shown ? m.secret_hide({ name }) : m.secret_show({ name })}
              disabled={disabled}
              onClick={() => setShown(!shown)}
            >
              {shown ? <EyeOff /> : <Eye />}
            </Button>
            {files && (
              <>
                <input
                  ref={chooser}
                  type="file"
                  hidden
                  onChange={({ currentTarget: from }) => {
                    void take(from.files?.[0])
                    from.value = "" // the same one can be chosen again
                  }}
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  className={tool}
                  aria-label={m.secret_choose({ name })}
                  disabled={disabled}
                  onClick={() => chooser.current!.click()}
                >
                  <Paperclip />
                </Button>
              </>
            )}
          </div>
        </div>
      )}
      {wrong && (
        <p role="alert" className="remark text-stuck">
          {wrong}
        </p>
      )}
    </Field>
  )
}

/** Notes whether most of something is on the screen, for the line over where one writes. */
function useSight(id: string) {
  const box = useRef<HTMLElement>(null)
  useEffect(() => {
    const seen = new IntersectionObserver(
      ([now]) => sight.set(new Map(sight.get()).set(id, now!.intersectionRatio >= 0.5)),
      { threshold: 0.5 },
    )
    seen.observe(box.current!)
    return () => {
      seen.disconnect()
      const left = new Map(sight.get())
      left.delete(id)
      sight.set(left)
    }
  }, [id])
  return box
}

/** Over where one writes, that something is waited for that is not on the screen, and the way
 * there. */
export function Waits({
  conversation,
  name,
  far,
}: {
  conversation: string
  name(id: string): string
  /** Whether one is further up than the page has read, and the way to it if it is. */
  far(id: string): (() => void) | undefined
}) {
  const seen = sight.use()
  const one = useWaiting(conversation).find((r) => seen.get(r.id) === false || far(r.id))
  if (!one) return null
  const go = far(one.id)
  return (
    <div className="mb-3 flex items-center gap-3 border bg-card py-1.5 pr-1.5 pl-3.5">
      <span className="ui min-w-0 flex-1 truncate">
        {m.secret_waits({ name: name(one.agentId), names: namesOf(one) })}
      </span>
      <Button
        variant="ghost"
        size="sm"
        className="max-md:h-11"
        onClick={() => {
          if (go) return go()
          const card = document.querySelector(`[data-secret="${one.id}"]`)
          card?.scrollIntoView({ block: "center" })
          card?.querySelector("input")?.focus({ preventScroll: true })
        }}
      >
        {m.secret_view()}
      </Button>
    </div>
  )
}
