import { cn } from "cn"
import { ChevronLeft, ChevronRight, Download, File as Icon, X } from "lucide-react"
import { type ReactNode, useState } from "react"

import { inColour } from "@/lib/emoji"
import { address, type Kept, sized } from "@/lib/files"
import { locale } from "@/lib/look"
import { plain } from "@/lib/plain"
import { stickerWord } from "@/lib/stickers"
import { m } from "@/paraglide/messages"
import { Sticker } from "@/sticker"
import { Button, buttonVariants } from "@/ui/button"
import { Dialog, DialogClose, DialogContent, DialogTitle } from "@/ui/dialog"
import { Voice } from "@/voice"

/** The files of a message, whoever sent it: the pictures as they are, stickers as what
 * they are, and whatever else there is as something to save. */
export function Files({ files, among }: { files: Kept[]; among?: "records" | "steps" }) {
  const [open, setOpen] = useState<number>()
  const stickers = files.filter((f) => f.sticker)
  const pictures = files.filter((f) => f.width > 0 && !f.sticker)
  const others = files.filter((f) => f.width === 0 && !f.voice && !f.sticker)
  if (files.length === 0) return null
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-1.5 py-1">
      {stickers.map((file) => (
        <Alone key={file.id} file={file} className={among === "records" ? "size-24" : "size-40"} />
      ))}
      {pictures.length > 0 && (
        <div
          className={cn(
            "grid gap-1",
            pictures.length > 1 && (among === "steps" ? "w-160 max-w-full" : "w-96 max-w-full"),
            // Four are two and two, and any others stand three to a row.
            pictures.length === 2 || pictures.length === 4 ? "grid-cols-2" : "grid-cols-3",
            pictures.length === 1 && "grid-cols-[minmax(0,1fr)]",
          )}
        >
          {pictures.map((file, i) => (
            <Picture
              key={file.id}
              file={file}
              alone={pictures.length === 1}
              page={among === "steps"}
              open={() => setOpen(i)}
            />
          ))}
        </div>
      )}
      {files.map((file) => file.voice && <Voice key={file.id} file={file} />)}
      {others.map((file) => (
        <a
          key={file.id}
          href={address(file, "?download")}
          download
          aria-label={m.files_download({ name: file.name })}
          className="flex min-h-11 w-72 max-w-full items-center gap-3 border px-3 py-1.5 text-foreground! no-underline hover:bg-accent"
        >
          <Icon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
          <span className="min-w-0 flex-1">
            <span title={file.name} className="ui block truncate">
              {file.name}
            </span>
            <span className="caption block text-muted-foreground">
              {sized(file.size, locale.get())}
            </span>
          </span>
          <Download aria-hidden className="size-4 shrink-0 text-muted-foreground" />
        </a>
      ))}
      {open !== undefined && pictures[open] && <One pictures={pictures} at={open} show={setOpen} />}
    </div>
  )
}

/** A sticker is a message of its own, and what cannot be shown of it is told by the emoji
 * it stands for. */
function Alone({ file, className }: { file: Kept; className: string }) {
  const { name, emoji } = file.sticker!
  return (
    <Sticker
      of={file}
      label={name ? m.sticker_named({ name }) : stickerWord(emoji)}
      instead={
        emoji ? (
          <>
            <span className="sr-only">{stickerWord(emoji)}</span>
            <span aria-hidden className="block font-emoji text-6xl leading-tight">
              {inColour(plain(emoji))}
            </span>
          </>
        ) : (
          <p className="ui text-muted-foreground">{m.sticker_unseen()}</p>
        )
      }
      className={cn(
        "block max-w-full bg-left object-left in-[.lt-message--own]:bg-right in-[.lt-message--own]:object-right",
        className,
      )}
    />
  )
}

/** It has its place before it is there, so that nothing moves when it comes. What a coding
 * agent looks at is mostly a `page`, whose words are to be read, whose beginning says what
 * it is, and which may be as light as what is around it. */
function Picture({
  file,
  alone,
  page,
  open,
}: {
  file: Kept
  alone: boolean
  page: boolean
  open(): void
}) {
  const [lost, setLost] = useState(false)
  const { name, width, height } = file
  // As large as one alone gets, in either direction.
  const longest = page ? 640 : 320
  const scale = Math.min(1, longest / width, longest / height)
  return (
    <button
      type="button"
      aria-label={m.files_open({ name })}
      onClick={open}
      className={cn(
        "relative block max-w-full cursor-zoom-in overflow-hidden bg-muted outline-none focus-visible:ring-3 focus-visible:ring-ring",
        // Whatever its shape, one can see it and hit it.
        alone ? "min-h-11 min-w-11" : page ? "aspect-video" : "aspect-square",
        page && "border",
      )}
      style={alone ? { width: width * scale, aspectRatio: `${width} / ${height}` } : undefined}
    >
      {lost ? (
        <span className="caption absolute inset-0 grid place-items-center p-2 text-muted-foreground">
          {m.files_unseen()}
        </span>
      ) : (
        <img
          src={pictureOf(file)}
          alt=""
          decoding="async"
          className={cn("absolute inset-0 size-full object-cover", page && "object-top")}
          onError={() => setLost(true)}
        />
      )}
    </button>
  )
}

export const corner = "max-md:size-11 pointer-coarse:size-11"

/** Something as large as the window lets it be, with its name over it and what can
 * be done with it. */
export function Large({
  name,
  tools,
  close,
  onKey,
  children,
}: {
  name: string
  tools?: ReactNode
  close(): void
  onKey?(key: string): void
  children: ReactNode
}) {
  return (
    <Dialog open onOpenChange={(opened) => !opened && close()}>
      <DialogContent
        showCloseButton={false}
        className="h-dvh max-w-none! grid-cols-[minmax(0,1fr)] grid-rows-[auto_minmax(0,1fr)] gap-0 bg-background p-0 pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)] ring-0"
        onKeyDown={({ key }) => onKey?.(key)}
      >
        <div className="flex h-14 min-w-0 items-center gap-1 border-b pr-2 pl-5 max-md:pl-3.5">
          <DialogTitle title={name} className="ui-strong min-w-0 flex-1 truncate">
            {name}
          </DialogTitle>
          {tools}
          <DialogClose
            render={
              <Button
                variant="ghost"
                size="icon"
                aria-label={m.dialog_close()}
                className={corner}
              />
            }
          >
            <X />
          </DialogClose>
        </div>
        {/* Beside the picture one closes it, as under any dialog. */}
        {/* oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions -- with keys Escape does it, and the button */}
        <div
          className="grid min-h-0 grid-cols-[minmax(0,1fr)] grid-rows-[minmax(0,1fr)] place-items-center p-4 max-md:p-0"
          onClick={({ target, currentTarget }) => target === currentTarget && close()}
        >
          {children}
        </div>
      </DialogContent>
    </Dialog>
  )
}

/** Where a picture is, or the smaller copy of it if there is one. */
export const pictureOf = (file: Kept, whole = false) =>
  address(file, !whole && file.small ? "?small" : "")

/** One of the pictures, and the way to the others. */
export function One({
  pictures,
  at,
  show,
}: {
  pictures: Kept[]
  at: number
  show(at: number | undefined): void
}) {
  const file = pictures[at]!
  const count = pictures.length
  const step = (by: number) => count > 1 && show((at + by + count) % count)
  return (
    <Large
      name={file.name}
      close={() => show(undefined)}
      onKey={(key) => {
        if (key === "ArrowLeft") step(-1)
        else if (key === "ArrowRight") step(1)
      }}
      tools={
        <>
          {count > 1 && (
            <>
              <output className="label px-1.5 whitespace-nowrap text-muted-foreground tabular-nums">
                {m.files_of({ at: at + 1, count })}
              </output>
              <Button
                variant="ghost"
                size="icon"
                aria-label={m.files_before()}
                className={corner}
                onClick={() => step(-1)}
              >
                <ChevronLeft />
              </Button>
              <Button
                variant="ghost"
                size="icon"
                aria-label={m.files_after()}
                className={corner}
                onClick={() => step(1)}
              >
                <ChevronRight />
              </Button>
            </>
          )}
          <a
            href={address(file, "?download")}
            download
            aria-label={m.files_download({ name: file.name })}
            className={cn(buttonVariants({ variant: "ghost", size: "icon" }), corner)}
          >
            <Download />
          </a>
        </>
      }
    >
      <img
        key={file.id}
        src={address(file)}
        alt={file.name}
        width={file.width}
        height={file.height}
        className="size-auto max-h-full max-w-full bg-contain bg-center object-contain"
        // Until all of it is there, the smaller one that is there already.
        style={file.small ? { backgroundImage: `url("${address(file, "?small")}")` } : undefined}
      />
    </Large>
  )
}
