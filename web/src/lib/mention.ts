import type { ReactNode } from "react"

import { m } from "@/paraglide/messages"
import { locales } from "@/paraglide/runtime"

import { spoken } from "./marked-lines"
import { counted, type Mark, placed } from "./marks"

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

/** The @ that is being written before the cursor, and what follows it. */
export function begun(text: string, cursor: number) {
  const before = text.slice(0, cursor)
  const from = Math.max(before.lastIndexOf("@"), before.lastIndexOf("＠"))
  // Of a block of code that is being written the end is not there yet.
  if (from < 0 || !signs(spoken(text), from) || !signs(spoken(before, true), from)) return undefined
  return { from, typed: before.slice(from + 1) }
}

/** Those whose names or handles begin with what follows an @. */
export const beginning = (typed: string, people: Person[]) =>
  people.filter((p) => called(p).some((name) => name.startsWith(typed.toLowerCase())))

/** Whether a word ends there: Bea is not meant by Beatrix. */
const ends = (text: string, at: number) =>
  !(wordy.test(text.charAt(at - 1)) && wordy.test(text.charAt(at)))

/** Whom a message names with an @ anywhere in it but in what it quotes and in code, by name or by
 * handle. Nobody is named where a file is, whose path may begin as somebody is called. This alone decides whom it goes to and what the page shows of that. The names may have spaces within, and in
 * Chinese the words follow without one. An @ before anything else is only a sign. */
export function named(written: string, people: Person[], files: Mark[] = []) {
  let text = spoken(written)
  for (const { from, to } of placed(written, files))
    text = text.slice(0, from) + " ".repeat(to - from) + text.slice(to)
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
  const marks: Mark[] = []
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
    marks.push({ start: at, end: start + found.name.length, who: found.who?.id })
    at = start + found.name.length
  }
  return {
    /** Nobody by name where it is for all. */
    to: all ? [] : [...to].filter((p) => !p.joins),
    /** Those who come with it, which is for them in any case. */
    joins: [...to].filter((p) => p.joins),
    all,
    /** Where it names those it is for. Whoever it names besides everybody is one of all. */
    marks: counted(
      written,
      marks.filter(({ who }) => !all || who === undefined),
    ),
    /** It says nothing but the names. */
    bare: text === written && (all || to.size > 0) && /^[\s,，、]*$/.test(rest),
  }
}
