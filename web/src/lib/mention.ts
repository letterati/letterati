import type { ReactNode } from "react"

import { m } from "@/paraglide/messages"
import { locales } from "@/paraglide/runtime"

import { unquoted } from "./marked-lines"

/** Somebody who can be named. */
export interface Person {
  id: string
  name: string
  /** Names it as well. */
  handle?: string
  hue?: number
  /** Stands for its name in the portrait, instead of the first letter. */
  mark?: ReactNode
  /** Its avatar, among the files. */
  avatarFileId?: string
  /** It is paused, has parted from the user, or cannot hear anything any more. */
  away?: boolean
  /** It is not there, and comes with the message that names it. */
  joins?: boolean
  /** They are neither an agent nor the user, and what they typed is no Markdown. */
  external?: boolean
}

const wordy = /[\p{Script=Latin}\p{Script=Cyrillic}\p{Script=Greek}\p{N}_]/u

const called = ({ name, handle }: Person) =>
  [name, handle].flatMap((one) => (one ? [one.toLowerCase()] : []))

/** Whether an @ there is one: in an address of mail it names nobody. */
const signs = (text: string, at: number) =>
  /[@＠]/.test(text.charAt(at)) && !wordy.test(text.charAt(at - 1))

/** The @ that is being written before the cursor, and those whose names or
 * handles begin with what follows it. */
export function mention(text: string, cursor: number, people: Person[]) {
  const before = text.slice(0, cursor)
  const from = Math.max(before.lastIndexOf("@"), before.lastIndexOf("＠"))
  if (from < 0 || !signs(unquoted(text), from)) return undefined
  const typed = before.slice(from + 1).toLowerCase()
  const found = people.filter((p) => called(p).some((name) => name.startsWith(typed)))
  return found.length > 0 ? { from, found } : undefined
}

/** Whether a word ends there: Bea is not meant by Beatrix. */
const ends = (text: string, at: number) =>
  !(wordy.test(text.charAt(at - 1)) && wordy.test(text.charAt(at)))

/** Whom a message names with an @ anywhere in it but in what it quotes, by name or by handle. This alone
 * decides whom it goes to and what the page shows of that. The names may have spaces within, and in
 * Chinese the words follow without one. An @ before anything else is only a sign. */
export function named(written: string, people: Person[]) {
  const text = unquoted(written)
  // It may have been written while the page was in another language.
  const everybody = locales.map((locale) => ({
    name: m.room_everyone({}, { locale }),
    who: undefined,
  }))
  const names = [
    ...people.flatMap((who) => called(who).map((name) => ({ name, who }))),
    ...everybody,
  ]
  const to = new Set<Person>()
  let all = false
  let rest = ""
  let at = 0
  while (at < text.length) {
    const start = at + 1
    const [found] = signs(text, at)
      ? names
          .filter(({ name }) => {
            const end = start + name.length
            return text.slice(start, end).toLowerCase() === name.toLowerCase() && ends(text, end)
          })
          .toSorted((a, b) => b.name.length - a.name.length)
      : []
    if (!found) {
      rest += text.charAt(at++)
      continue
    }
    if (found.who) to.add(found.who)
    else all = true
    at = start + found.name.length
  }
  return {
    /** Nobody by name where it is for all. */
    to: all ? [] : [...to].filter((p) => !p.joins),
    /** Those who come with it, which is for them in any case. */
    joins: [...to].filter((p) => p.joins),
    all,
    /** It says nothing but the names. */
    bare: text === written && (all || to.size > 0) && /^[\s,，、]*$/.test(rest),
  }
}
