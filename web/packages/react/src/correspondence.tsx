"use client"
import { useId, useState, type CSSProperties, type ReactNode, type Ref } from "react"
import { Button } from "./controls"
import { cx } from "./cx"
import { useWords } from "./Lang"
import { Halo, type HaloProps } from "./Light"
import { Sort } from "./Logo"

/** A person or an agent. One type for both, on purpose. */
export interface Correspondent {
  name: string
  /** Always the truth. Other strings are shown as they are. */
  standing?: "person" | "agent" | (string & {})
  /** a city, or where the agent runs */
  place?: string
  /** portrait URL */
  src?: string
}

export interface MedallionProps {
  name?: string
  src?: string
  /** height in px; the width is 0.8 of it */ size?: number
  className?: string
}
export function Medallion({ name = "", src, size = 40, className }: MedallionProps) {
  return (
    <span
      className={cx("lt-medallion", className)}
      style={{ width: size * 0.8, height: size, fontSize: size * 0.5 }}
      aria-hidden="true"
    >
      {src ? <img src={src} alt="" /> : <span>{([...name.trim()][0] || "·").toUpperCase()}</span>}
    </span>
  )
}

export interface BylineProps extends Correspondent {
  date?: string
}
export function Byline({ name, standing = "person", place, date }: BylineProps) {
  const w = useWords(),
    shown = standing === "person" ? w.person : standing === "agent" ? w.agent : standing
  return (
    <span className="lt-byline">
      <strong className="ui-strong">{name}</strong>
      <span className="lt-byline-meta label">
        {[shown, place, date].filter(Boolean).join(w.join)}
      </span>
    </span>
  )
}

const MARKS = ["*", "†", "§", "¶"]
const noteMark = (i: number) => MARKS[i % 4]!.repeat(1 + Math.floor(i / 4))
/** The mark of a note, in running text: <Letter.Cite n={1} /> */
export function Cite({ n = 1 }: { n?: number }) {
  const w = useWords()
  return (
    <sup className="lt-cite" aria-label={w.note(n)}>
      {noteMark(n - 1)}
    </sup>
  )
}

export type LetterState = "writing" | "awaiting" | "sent" | "done" | "failed"
export interface StatusProps {
  state?: LetterState
  children?: ReactNode
}
export function Status({ state = "sent", children }: StatusProps) {
  const w = useWords()
  return (
    <span
      className={cx("lt-status", `lt-status--${state}`, "note")}
      role={state === "writing" ? "status" : undefined}
    >
      {children || w[state]}
    </span>
  )
}

export interface Note {
  text: string
  href?: string
}
export interface LetterProps {
  from: Correspondent
  date?: string
  /** marked * † § ¶ in order */ notes?: (string | Note)[]
  status?: LetterState
  children?: ReactNode
  className?: string
}
export function Letter({ from, date, notes, status, children, className }: LetterProps) {
  const w = useWords()
  return (
    <article className={cx("lt-letter", className)} aria-label={w.letterFrom(from.name)}>
      <Medallion name={from.name} src={from.src} />
      <div className="lt-letter-main">
        <header>
          <Byline {...from} date={date} />
          {status && <Status state={status} />}
        </header>
        <div className="lt-letter-body letter">{children}</div>
        {!!notes?.length && (
          <ol className="lt-notes note">
            {notes.map((n, i) => {
              const o = typeof n === "string" ? ({ text: n } as Note) : n
              return (
                // oxlint-disable-next-line react/no-array-index-key -- a note is known by its place
                <li key={i}>
                  <span className="lt-notes-mark" aria-hidden="true">
                    {noteMark(i)}
                  </span>
                  {o.href ? <a href={o.href}>{o.text}</a> : <span>{o.text}</span>}
                </li>
              )
            })}
          </ol>
        )}
      </div>
    </article>
  )
}
Letter.Cite = Cite

export interface QuoteProps {
  children?: ReactNode
  from?: BylineProps
  className?: string
}
const mark = (r: number) => (
  <svg viewBox="-116 -210 232 420" aria-hidden="true">
    <Sort x={0} y={r ? 104 : -104} s={1} r={r} />
  </svg>
)
/** The mark, opened, with someone's own words inside. */
export function Quote({ children, from, className }: QuoteProps) {
  return (
    <figure className={cx("lt-quote", className)}>
      <blockquote className="heading-2">
        <span className="lt-quote-open">{mark(180)}</span>
        {children}
        <span className="lt-quote-close">{mark(0)}</span>
      </blockquote>
      {from && (
        <figcaption>
          <Byline {...from} />
        </figcaption>
      )}
    </figure>
  )
}

export interface RequestProps {
  who: string
  /** a question that can be answered with yes */
  ask: ReactNode
  /** what will happen, and what will not */
  children?: ReactNode
  primary?: string
  secondary?: string
  decline?: string
  onAllow?(): void
  onEdit?(): void
  onDecline?(): void
  /** what was decided; given, the buttons and the red are gone */
  settled?: ReactNode
}
/** An agent asks before it acts. The one place where the red ink belongs; one on a screen. */
export function Request({
  who,
  ask,
  children,
  primary,
  secondary,
  decline,
  onAllow,
  onEdit,
  onDecline,
  settled,
}: RequestProps) {
  const w = useWords()
  return (
    <section
      className={cx("lt-request", Boolean(settled) && "lt-request--settled")}
      aria-label={w.asks(who)}
    >
      <p className="lt-request-eyebrow label">{settled ? w.settled : w.awaits}</p>
      <h3 className="heading-2">{ask}</h3>
      {children && <div className="lt-request-body note">{children}</div>}
      {settled ? (
        <p className="lt-request-settled ui">{settled}</p>
      ) : (
        <div className="lt-actions">
          <Button variant="waiting" onClick={onAllow}>
            {primary || w.allow}
          </Button>
          {secondary && (
            <Button variant="secondary" onClick={onEdit}>
              {secondary}
            </Button>
          )}
          <Button variant="quiet" onClick={onDecline}>
            {decline || w.decline}
          </Button>
        </div>
      )}
    </section>
  )
}

export interface ComposerProps {
  /** whom it goes to; several names are joined as the language does */
  to?: string | string[]
  /** Say whom it goes to only to a screen reader: where one agent is in the room, or the name already stands above. */
  hideTo?: boolean
  /** 0–359, the colour of whom it goes to; while someone works, of whoever that is. The edge of the box is drawn in it. */
  hue?: number
  /** someone in the room is at work: the line round the box runs. Say over the box what is being done. */
  working?: boolean
  /** The portrait whose light runs down to this box, where `Light` is given the box as `into`. Several are given as they are to `Light`; `hue` is then left out. */
  from?: HaloProps["from"]
  value?: string
  defaultValue?: string
  placeholder?: string
  sendLabel?: string
  /** stands over the text, inside the box: the words being answered, the files that go with it */
  above?: ReactNode
  /** small controls at the foot of the box: a file, the model, the microphone */
  tools?: ReactNode
  /** Enter sends and Shift + Enter starts a line, as in any chat. A letter leaves it out: there ⌘/Ctrl + Enter sends. */
  enterSends?: boolean
  /** it may go without a word, such as with a file alone */
  ready?: boolean
  /** the field itself, to put the cursor there */
  fieldRef?: Ref<HTMLTextAreaElement>
  /** for a list that opens over the box while one writes, such as of names: which it is, and which row of it is marked */
  list?: { id: string; active?: string }
  onChange?(value: string): void
  onSend?(value: string): void
}
export function Composer({
  to = "Ferney",
  hideTo = false,
  hue,
  working,
  value,
  defaultValue = "",
  onChange,
  onSend,
  placeholder,
  sendLabel,
  above,
  tools,
  enterSends = false,
  ready = false,
  fieldRef,
  list,
  from,
}: ComposerProps) {
  const w = useWords(),
    id = useId(),
    [own, set] = useState(defaultValue),
    [lit, light] = useState(false),
    v = value ?? own,
    can = ready || Boolean(v.trim())
  const send = () => {
    if (can) {
      onSend?.(v)
      if (value === undefined) set("")
    }
  }
  return (
    <form
      className={cx(
        "lt-composer",
        "lt-lit",
        Boolean(tools) && "lt-composer--tools",
        hue !== undefined && "party",
      )}
      style={{ "--lt-hue": hue } as CSSProperties}
      onSubmit={(e) => {
        e.preventDefault()
        send()
      }}
    >
      <Halo hue={hue} working={working} lit={lit} stir={v} from={from} />
      <label className={cx("label", hideTo && "lt-composer-to--hidden")} htmlFor={id}>
        {w.to([to].flat().join(w.between))}
      </label>
      {above && <div className="lt-composer-above">{above}</div>}
      <textarea
        id={id}
        ref={fieldRef}
        onFocus={() => light(true)}
        onBlur={() => light(false)}
        className="letter"
        rows={2}
        value={v}
        aria-controls={list?.id}
        aria-activedescendant={list?.active}
        placeholder={placeholder || w.placeholder}
        enterKeyHint={enterSends ? "send" : undefined}
        onChange={(e) => {
          set(e.target.value)
          onChange?.(e.target.value)
        }}
        onKeyDown={(e) => {
          if (
            e.key === "Enter" &&
            !e.nativeEvent.isComposing &&
            (e.metaKey || e.ctrlKey || (enterSends && !e.shiftKey))
          ) {
            e.preventDefault()
            send()
          }
        }}
      />
      {tools && <div className="lt-composer-tools">{tools}</div>}
      <Button type="submit" disabled={!can}>
        {sendLabel || w.send}
      </Button>
    </form>
  )
}

export interface ContentsItem {
  title: string
  with: string
  date?: string
  state?: LetterState
}
export interface ContentsProps {
  title?: string
  items?: ContentsItem[]
  active?: number
  onSelect?(index: number): void
}
export function Contents({ title, items, active = 0, onSelect }: ContentsProps) {
  const w = useWords(),
    t = title || w.letters
  return (
    <nav className="lt-contents" aria-label={t}>
      <h2 className="heading-2">{t}</h2>
      <ol>
        {items?.map((it, i) => (
          // oxlint-disable-next-line react/no-array-index-key -- an item is known by its place
          <li key={i}>
            <button
              type="button"
              className={cx(i === active && "is-active")}
              aria-current={i === active ? "true" : undefined}
              onClick={() => onSelect?.(i)}
            >
              <span className="lt-contents-title letter">{it.title}</span>
              <span className="lt-contents-meta label">
                <span>{it.with}</span>
                {it.state ? <Status state={it.state} /> : <span>{it.date}</span>}
              </span>
            </button>
          </li>
        ))}
      </ol>
    </nav>
  )
}
