import type { ReactNode } from "react"

/** Somebody who can be named. */
export interface Person {
  id: string
  name: string
  /** Names it as well. */
  handle?: string
  hue?: number
  /** Stands for its name in the portrait, instead of the first letter. */
  mark?: ReactNode
}

/** What stands behind an @ that is being written. */
export type Mention =
  /** Those whose names or handles begin so, to choose from. */
  | { from: number; found: Person[] }
  /** A whole name or handle, and where the words go on after it. */
  | { from: number; person: Person; end: number }

const wordy = /[\p{Script=Latin}\p{Script=Cyrillic}\p{Script=Greek}\p{N}_]/u

/** Looks for the @ before the cursor. The words behind it are not a part of
 * the name: in Chinese they follow without a space, and names may have spaces
 * within. An address of mail has an @ too, and names nobody. */
export function mention(text: string, cursor: number, people: Person[]): Mention | undefined {
  const before = text.slice(0, cursor)
  const from = Math.max(before.lastIndexOf("@"), before.lastIndexOf("＠"))
  if (from < 0 || wordy.test(before.charAt(from - 1))) return undefined
  const typed = before.slice(from + 1).toLowerCase()
  const found = people.filter((p) => called(p).some((name) => name.startsWith(typed)))
  if (found.length > 0) return { from, found }
  const [whole] = people
    .flatMap((person) => called(person).map((name) => ({ person, name })))
    .filter(({ name }) => typed.startsWith(name) && ends(typed, name.length))
    .toSorted((a, b) => b.name.length - a.name.length)
  if (!whole) return undefined
  return { from, person: whole.person, end: from + 1 + whole.name.length }
}

const called = ({ name, handle }: Person) =>
  [name, handle].flatMap((one) => (one ? [one.toLowerCase()] : []))

/** Whether a word ends there: Bea is not meant by Beatrix. */
const ends = (text: string, at: number) =>
  !(wordy.test(text.charAt(at - 1)) && wordy.test(text.charAt(at)))

/** The words once somebody is named. Whom they are for stands over them, so a
 * name they begin with is left out; within a sentence it is needed. */
export function named(text: string, from: number, end: number, name: string) {
  const before = text.slice(0, from)
  return before.trim() ? before + name + text.slice(end) : text.slice(end).trimStart()
}
