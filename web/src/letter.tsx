import type { Letter } from "@rpc/letterati/v1/agents_pb"

import { locale } from "@/lib/look"
import { zone } from "@/lib/talk"
import { m } from "@/paraglide/messages"

/** A dateline in the language of the page. */
export const date = (at: number, timeZone: string) => {
  const options = { year: "numeric", month: "long", day: "numeric" } as const
  try {
    return new Date(at).toLocaleDateString(locale.get(), { ...options, timeZone })
  } catch {
    // The core may know zones this browser does not.
    return new Date(at).toLocaleDateString(locale.get(), options)
  }
}

export type Sheet = Pick<Letter, "to" | "text" | "sign" | "place">

/** The letter as it was sent: on the page where it is read, and later among
 * the messages. */
export function Written({
  letter,
  at,
  zone: where,
  small = false,
}: {
  letter: Sheet
  at?: number
  zone?: string
  small?: boolean
}) {
  const day = at && date(at, where || zone)
  return (
    <>
      <p className={`flex items-baseline gap-2.5 ${small ? "letter" : "heading-2"}`}>
        <span>{m.first_to()}</span>
        <span className="min-w-0 break-words">{letter.to}</span>
      </p>
      <p className={`letter break-words whitespace-pre-line ${small ? "mt-2" : "mt-4"}`}>
        {letter.text}
      </p>
      <div className={`text-right ${small ? "mt-4" : "mt-7"}`}>
        {letter.sign && <p className="letter">{letter.sign}</p>}
        <p className="note text-muted-foreground">
          {letter.place && day
            ? m.first_dateline({ place: letter.place, date: day })
            : letter.place || day}
        </p>
      </div>
    </>
  )
}
