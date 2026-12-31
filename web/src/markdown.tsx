import { Link } from "@tanstack/react-router"
import { astToJSX, type MarkdownToJSX, parser, RuleType } from "markdown-to-jsx/react"
import { type ComponentProps, Fragment, memo, type ReactNode } from "react"

import { Code } from "@/coloured"
import { eased, whole } from "@/lib/emphasis"
import { plain } from "@/lib/plain"
import { pieces, roomAt, roomsIn } from "@/lib/room-link"
import { useFound } from "@/lib/rooms"
import { hidden, type Stuck } from "@/lib/stickers"
import { m } from "@/paraglide/messages"
import { RoomCard, RoomName } from "@/room-link"
import { Inline } from "@/sticker"

interface Inner {
  children?: ReactNode
}

const Outside = ({ href, children }: { href: string } & Inner) => (
  <a href={href} target="_blank" rel="noreferrer" className="text-primary underline">
    {children}
  </a>
)

const web = (address?: string) => (address && /^https?:\/\//i.test(address) ? address : undefined)

/** Of this page's own addresses only a room is linked: a file of the machine it works
 * on, for one, is no page of this one. */
function Anchor({ href, children }: ComponentProps<"a">) {
  const room = roomAt(href)
  if (room)
    return (
      <ToRoom id={room} href={href!}>
        {children}
      </ToRoom>
    )
  const to = web(href)
  return to ? <Outside href={to}>{children}</Outside> : <span title={href}>{children}</span>
}

/** An agent links a room with the address of these pages where that is known to it, and
 * else without. What is not found here may be a room of another Letterati. */
function ToRoom({ id, href, children }: { id: string; href: string } & Inner) {
  const room = useFound([id]).get(id)
  if (room) return <RoomName room={room} />
  const to = web(href)
  if (to && !to.startsWith(`${globalThis.location?.origin}/`))
    return <Outside href={to}>{children}</Outside>
  return (
    <Link to="/rooms/$roomId" params={{ roomId: id }} className="text-primary underline">
      {children}
    </Link>
  )
}

/** A paragraph with links to rooms, of which some are shown by themselves. */
function WithRooms({
  of,
  ends,
  draw,
}: {
  of: MarkdownToJSX.ASTNode[]
  /** The message ends with it. */
  ends: boolean
  draw(nodes: MarkdownToJSX.ASTNode[]): ReactNode
}) {
  const found = useFound(roomsIn(of))
  return pieces(of, ends, (id) => found.has(id)).map((one, i) =>
    "room" in one ? (
      // oxlint-disable-next-line react/no-array-index-key -- they never change places
      <RoomCard key={i} room={found.get(one.room)!} />
    ) : (
      // oxlint-disable-next-line react/no-array-index-key -- they never change places
      <p key={i}>{draw(one.words)}</p>
    ),
  )
}

/** Showing it would tell its host who reads this, and when. */
function Picture({ src, alt }: ComponentProps<"img">) {
  const to = web(typeof src === "string" ? src : undefined)
  const name = alt || to || ""
  return to ? <Outside href={to}>{name}</Outside> : <span>{name}</span>
}

const cell = "border px-2.5 py-1 align-top"
const list = "grid grid-cols-[minmax(0,1fr)] gap-1 pl-6"
// The page has a title of its own, over what is said there. Below the first,
// a heading is as large as the text. What tells whose it is, is the space: each
// takes some of the gap below it and adds to the one above.
const Title = ({ children }: Inner) => (
  <h3 className="heading-2 not-first:pt-4 not-last:-mb-1">{children}</h3>
)
const Heading = ({ children }: Inner) => (
  <h4 className="not-first:pt-2.5 not-last:-mb-1.5">
    <strong>{children}</strong>
  </h4>
)
const Small = ({ children }: Inner) => (
  <h5 className="ui-strong not-first:pt-2.5 not-last:-mb-1.5">{children}</h5>
)

/** What an article may be made of. Each takes from the text only what is named
 * here: no ids, no classes, no styles. */
const overrides: MarkdownToJSX.Overrides = {
  a: Anchor,
  img: Picture,
  h1: Title,
  h2: Heading,
  h3: Small,
  h4: Small,
  h5: Small,
  h6: Small,
  ul: ({ children }: Inner) => <ul className={`${list} list-disc`}>{children}</ul>,
  ol: ({ children, start }: ComponentProps<"ol">) => (
    <ol start={start} className={`${list} list-decimal`}>
      {children}
    </ol>
  ),
  li: ({ children }: Inner) => (
    <li className="[&>:is(ul,ol,p+p,pre)]:mt-1 has-[>input]:-ml-5 has-[>input]:list-none">
      {children}
    </li>
  ),
  input: ({ checked }: ComponentProps<"input">) => (
    <input type="checkbox" checked={checked} disabled className="mr-1.5 align-middle" />
  ),
  blockquote: ({ children }: Inner) => (
    <blockquote className="grid grid-cols-[minmax(0,1fr)] gap-2 border-l-2 pl-3 text-muted-foreground">
      {children}
    </blockquote>
  ),
  hr: () => <hr />,
  code: ({ children, className }: ComponentProps<"code">) => (
    <code className="code bg-muted px-1 py-0.5 in-[pre]:bg-transparent in-[pre]:p-0">
      {typeof children === "string" ? (
        <Code language={/^language-(\S+)/.exec(className ?? "")?.[1]}>{children}</Code>
      ) : (
        children
      )}
    </code>
  ),
  pre: ({ children }: Inner) => (
    <pre className="code max-w-none! bg-muted px-3 py-2 wrap-anywhere whitespace-pre-wrap">
      {children}
    </pre>
  ),
  // One that is wider than the page is moved within a frame of its own.
  table: ({ children }: Inner) => (
    <section
      aria-label={m.table_label()}
      // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- the keys scroll it
      tabIndex={0}
      className="max-w-none! overflow-x-auto outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      <table className="ui border-collapse wrap-normal">{children}</table>
    </section>
  ),
  th: ({ children, style }: ComponentProps<"th">) => (
    <th className={`${cell} bg-muted text-left font-semibold`} style={aligned(style)}>
      {children}
    </th>
  ),
  td: ({ children, style }: ComponentProps<"td">) => (
    <td className={cell} style={aligned(style)}>
      {children}
    </td>
  ),
}

const aligned = (style: ComponentProps<"td">["style"]) =>
  style?.textAlign ? { textAlign: style.textAlign } : undefined

const options: MarkdownToJSX.Options = {
  overrides,
  disableParsingRawHTML: true,
  forceBlock: true,
  // Lines between two rules at the beginning are words like any other.
  preserveFrontmatter: true,
  wrapper: null,
}

/** Writes the custom emoji again wherever they are no words, as in code. */
function written<T>(made: T, back: (text: string) => string): T {
  if (typeof made === "string") return back(made) as T
  if (Array.isArray(made)) return made.map((one: unknown) => written(one, back)) as T
  if (!made || typeof made !== "object" || ("type" in made && made.type === RuleType.text))
    return made
  return Object.fromEntries(
    Object.entries(made).map(([key, value]) => [key, written<unknown>(value, back)]),
  ) as T
}

/** Draws a text. Custom emoji stand among its words: while Markdown is read there is one
 * character for each, so that it finds no HTML in them, and no mark in what they are called. */
function drawn(text: string, pictures: Stuck[] | undefined, cards: boolean) {
  const emoji = pictures && hidden(text, pictures)
  const read = whole(parser(eased(emoji ? emoji.text : text), options))
  const all = emoji ? written(read, emoji.back) : read
  const last = all.findLast((node) => node.type !== RuleType.refCollection)
  return astToJSX(all, {
    ...options,
    renderRule: (next, node, draw, state) => {
      if (emoji && node.type === RuleType.text)
        return (
          <Fragment key={state.key}>
            {emoji.split(node.text).map((one, i) =>
              // oxlint-disable-next-line react/no-array-index-key -- they never change places
              typeof one === "string" ? one : <Inline key={i} of={one} />,
            )}
          </Fragment>
        )
      if (
        cards &&
        node.type === RuleType.paragraph &&
        all.includes(node) &&
        roomsIn(node.children).length
      )
        return (
          <WithRooms
            key={state.key}
            of={node.children}
            ends={node === last}
            draw={(nodes) => draw(nodes, state)}
          />
        )
      return next()
    },
  })
}

/** What an agent or a coding agent wrote, set as an article. It is the word of a
 * stranger: no HTML of its own, nothing loaded from anywhere, and links only to
 * the web. A single line break stays one, as whoever writes in a chat means it;
 * Markdown alone would make a space of it. Only where there can be custom emoji, with
 * `emoji` for their pictures, is anything taken for one. With `cards` a room that is linked by
 * itself is shown as one. */
export const Article = memo(function Article({
  children,
  emoji,
  cards = false,
}: {
  children: string
  emoji?: Stuck[]
  cards?: boolean
}) {
  const text = plain(children)
  return (
    <div className="message grid grid-cols-[minmax(0,1fr)] gap-3 text-pretty wrap-anywhere whitespace-pre-line *:max-w-[40em]">
      {drawn(text, emoji, cards)}
    </div>
  )
})
