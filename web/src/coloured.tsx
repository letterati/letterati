import { Fragment, useEffect, useMemo, useState } from "react"

import { most } from "@/lib/diff"
import type { Asked } from "@/lib/highlight.worker"
import type { Piece, Written } from "@/lib/shiki"

/** Of more characters than this none are coloured: all of it is kept in memory by its
 * pieces, and nobody reads so much. */
const longest = 200_000

/** Reads code apart from the page: to begin with a language takes up to half a second,
 * in which nothing could be scrolled or typed. */
let reader: Worker | undefined

const none: Piece[][][] = []

/** The colours of the rows, in parts of `most`, and none until they are known: code can
 * be read before its language is loaded, and without. `language` is the path of a file
 * or what the fence of a block says. */
export function useColours(rows: Written[], language?: string) {
  const [known, setKnown] = useState<{ rows: Written[]; parts: Piece[][][] }>()
  useEffect(() => {
    const size = rows.reduce((n, { text }) => n + text.length + 1, 0)
    if (!language || size === 0 || size > longest) return
    reader ??= new Worker(new URL("./lib/highlight.worker.ts", import.meta.url), { type: "module" })
    const { port1, port2 } = new MessageChannel()
    port1.addEventListener("message", ({ data: parts }: MessageEvent<Piece[][][]>) =>
      setKnown({ rows, parts }),
    )
    port1.start()
    reader.postMessage({ rows, of: language } satisfies Asked, [port2])
    return () => port1.close()
  }, [rows, language])
  return known?.rows === rows ? known.parts : none
}

/** The colours of one row out of its parts. */
export const colourOf = (parts: Piece[][][], row: number) =>
  parts[Math.floor(row / most)]?.[row % most]

/** A line in its colours, or as it is until they are known. */
export const Coloured = ({ pieces, children }: { pieces?: Piece[]; children: string }) =>
  pieces?.length
    ? pieces.map(({ text, look }, i) =>
        look ? (
          // oxlint-disable-next-line react/no-array-index-key -- a piece is known by its place
          <span key={i} className={look}>
            {text}
          </span>
        ) : (
          text
        ),
      )
    : children

/** Code within a <pre>. */
export function Code({ language, children }: { language?: string; children: string }) {
  const rows = useMemo(
    () => (language ? children.split("\n").map((text): Written => ({ sign: " ", text })) : []),
    [language, children],
  )
  const parts = useColours(rows, language)
  if (parts.length === 0) return children
  return rows.map(({ text }, i) => (
    // oxlint-disable-next-line react/no-array-index-key -- a line is known by its place
    <Fragment key={i}>
      {i > 0 && "\n"}
      <Coloured pieces={colourOf(parts, i)}>{text}</Coloured>
    </Fragment>
  ))
}
