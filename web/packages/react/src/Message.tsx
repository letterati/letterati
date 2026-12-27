"use client"
import type { CSSProperties, ReactNode, Ref } from "react"
import { cx } from "./cx"
import { useWords } from "./Lang"

export interface SealProps {
  name?: string
  /** portrait URL */
  src?: string
  /** a drawing in place of the initial, such as a vendor's mark */
  mark?: ReactNode
  /** 0–360. The colour of one party, the only place where it shows. Leave it out for plain ink. */
  hue?: number
  /** px */
  size?: number
  /** The one that was chosen: filled with its colour. A photograph keeps a ring of it. */
  filled?: boolean
  /** the element itself, to give to `Light` as its source */
  portraitRef?: Ref<HTMLSpanElement>
  className?: string
}
/** The portrait of a person or an agent in the app: a circle at every size. The oval `Medallion` is for letters and print. */
export function Seal({
  name = "",
  src,
  mark,
  hue,
  size = 24,
  filled = false,
  portraitRef,
  className,
}: SealProps) {
  return (
    <span
      ref={portraitRef}
      className={cx(
        "lt-seal",
        hue !== undefined && "party",
        filled && "lt-seal--filled",
        className,
      )}
      style={{ width: size, height: size, fontSize: size * 0.58, "--lt-hue": hue } as CSSProperties}
      aria-hidden="true"
    >
      {src ? <img src={src} alt="" /> : (mark ?? ([...name.trim()][0] || "·").toUpperCase())}
    </span>
  )
}

export interface MessageProps {
  /** Who speaks. Leave it out for the reader's own words, which stand on the right, unsigned. */
  from?: { name: string } & Pick<SealProps, "src" | "mark" | "hue">
  /** Whom the words are for. Only where more than one agent is in the room. */
  to?: string | string[]
  date?: string
  /** where it came in, such as Telegram */
  via?: string
  /** goes on from the message above, by the same speaker */
  follows?: boolean
  /** Two alone need no names. The date then goes beneath, on the last message of a run. */
  unnamed?: boolean
  /** seen by its addressee only */
  whisper?: boolean
  quote?: { name: string; text: string }
  /** nothing but a sticker: the reader's own has no ground then */
  bare?: boolean
  state?: "sending" | "failed"
  /** the speaker's portrait, to give to `Light` as its source while he works */
  portraitRef?: Ref<HTMLSpanElement>
  /** small buttons: reply, react, keep. They stand beside the date and show on hover. On a touch screen only those with `data-stays` do, and a long press has to offer the rest; so has a context menu where there is no date. */
  actions?: ReactNode
  /** what others put on it, under the words */
  reactions?: ReactNode
  children?: ReactNode
  className?: string
}
/** One message in a room. Left and right part the reader from everyone else, never persons from agents. */
export function Message({
  from,
  to,
  date,
  via,
  follows = false,
  unnamed = false,
  whisper = false,
  quote,
  bare = false,
  state,
  portraitRef,
  actions,
  reactions,
  children,
  className,
}: MessageProps) {
  const w = useWords(),
    head = from && !follows,
    whom = to && [to].flat().join(w.between)
  const when = [date, date && via].filter(Boolean).join(" · ")
  const below = (!head || unnamed) && when
  const buttons = (apart: boolean) =>
    actions && (
      <div className={cx("lt-message-actions", apart && "lt-message-actions--apart")}>
        {actions}
      </div>
    )
  const note = [whom && w.to(whom), whisper && w.whisper].filter(Boolean).join(" · ")
  return (
    <article
      className={cx(
        "lt-message",
        from ? "lt-message--other" : "lt-message--own",
        follows && "lt-message--follows",
        unnamed && "lt-message--unnamed",
        whisper && "lt-message--whisper",
        bare && "lt-message--bare",
        state && `lt-message--${state}`,
        className,
      )}
      aria-label={from ? w.messageFrom(from.name) : w.yourMessage}
    >
      {head && (
        <header className="lt-message-head">
          <Seal {...from} portraitRef={portraitRef} />
          {!unnamed && (
            <>
              <strong className="ui-strong">{from.name}</strong>
              <span className="lt-message-meta caption">
                {[note, when].filter(Boolean).join(" · ")}
              </span>
              {when && buttons(false)}
            </>
          )}
        </header>
      )}
      {note && !from && !follows && <p className="lt-message-meta caption">{note}</p>}
      <div className="lt-message-line">
        <div className="lt-message-body message">
          {quote && (
            <blockquote className="lt-message-quote label">
              <strong>{quote.name}</strong> {quote.text}
            </blockquote>
          )}
          {children}
        </div>
      </div>
      {reactions && <div className="lt-message-reactions">{reactions}</div>}
      {(below || state === "failed") && (
        <div className="lt-message-foot">
          <p className="lt-message-meta caption">
            {below}
            {below && state === "failed" && " · "}
            {state === "failed" && <span className="lt-message-failed">{w.failed}</span>}
          </p>
          {below && buttons(false)}
        </div>
      )}
      {!when && buttons(true)}
    </article>
  )
}
