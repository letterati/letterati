import { cn } from "cn"

import { forwarded } from "@/lib/lines"
import type { Person } from "@/lib/mention"
import { plain } from "@/lib/plain"
import { By, type Reply } from "@/lib/reply"
import { m } from "@/paraglide/messages"
import { Sign, Sticker, Typed } from "@/sticker"

/** Whoever said what is replied to; nothing when that is not known. */
export const saidBy = ({ by, who }: Reply, called: (id: string) => Pick<Person, "name">) =>
  by === By.LETTERATI ? "Letterati" : by === By.USER ? m.reply_you() : who && called(who).name

/** The message that another is a reply to, over its words. Pressing it goes there. */
export function Replied({
  of,
  by,
  agent,
  go,
  className,
}: {
  of: Reply
  by: string
  /** What the agent is called that somebody can forward the words of. */
  agent: string
  go?(): void
  className?: string
}) {
  const { text, emoji, files, sticker, from } = of
  const said = plain(text) ? (
    <Typed text={plain(text)} emoji={emoji} />
  ) : sticker ? (
    <>
      {m.sticker()}{" "}
      {sticker.file ? (
        <Sticker
          of={sticker.file}
          still
          label={plain(sticker.emoji)}
          instead={<Sign of={sticker.emoji} />}
          className="inline-block size-6 align-[-0.45em]"
        />
      ) : (
        <Sign of={sticker.emoji} />
      )}
    </>
  ) : (
    files.map(plain).join(m.list_separator())
  )
  const inside = (
    <span className="lt-message-quote label mb-0! text-left">
      {by && <strong>{by}</strong>}{" "}
      {from && <span className="wrap-anywhere">{forwarded(from, agent)} </span>}
      {said || (!of.event && m.reply_gone())}
    </span>
  )
  return (
    <blockquote
      aria-label={by ? m.reply_to({ name: by }) : m.reply_to_message()}
      className={cn("min-w-0", className)}
    >
      {go ? (
        <button
          type="button"
          title={m.reply_original()}
          onClick={go}
          className="block max-w-full cursor-pointer touch-manipulation outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        >
          {inside}
        </button>
      ) : (
        inside
      )}
    </blockquote>
  )
}
