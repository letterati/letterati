import { cn } from "cn"
import { File as Icon, Paperclip, RotateCw, X } from "lucide-react"
import { useEffect, useRef, useState } from "react"

import { address, sized } from "@/lib/files"
import { locale } from "@/lib/look"
import { again, biggestFile, type Failure, remove, type Upload } from "@/lib/uploads"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

/** Folders look like files when they are dropped, but cannot be read. */
function dropped({ files, items }: DataTransfer) {
  const all = Array.from(files)
  const folder = Array.from(items)
    .filter((i) => i.kind === "file")
    .map((i) => i.webkitGetAsEntry()?.isDirectory)
  return {
    files: all.filter((_, i) => !folder[i]),
    folders: all.filter((_, i) => folder[i]),
  }
}

/** Tells of files that are dropped anywhere on the page, and whether some are
 * held over it. Without it the browser would leave the page for the file. */
export function useDrop(drop: (files: File[], folders: File[]) => void) {
  const [over, setOver] = useState(false)
  const heard = useRef(drop)
  useEffect(() => {
    heard.current = drop
  })
  useEffect(() => {
    const ended = new AbortController()
    const on = (name: "dragover" | "dragleave" | "drop", hear: (event: DragEvent) => void) =>
      window.addEventListener(
        name,
        (event) => {
          if (event.dataTransfer?.types.includes("Files")) hear(event)
        },
        { signal: ended.signal },
      )
    on("dragover", (event) => {
      // Something on the page takes it, where it would go elsewhere (`secret.tsx`).
      if (event.defaultPrevented) return setOver(false)
      event.preventDefault()
      event.dataTransfer!.dropEffect = "copy"
      setOver(true)
    })
    on("dragleave", (event) => {
      // Within the page it only goes from one thing to another.
      if (!event.relatedTarget) setOver(false)
    })
    on("drop", (event) => {
      setOver(false)
      if (event.defaultPrevented) return
      event.preventDefault()
      const { files, folders } = dropped(event.dataTransfer!)
      heard.current(files, folders)
    })
    return () => ended.abort()
  }, [])
  return over
}

/** The button that asks for files. */
export function Attach({ chosen }: { chosen(files: File[]): void }) {
  const input = useRef<HTMLInputElement>(null)
  return (
    <>
      <input
        ref={input}
        type="file"
        multiple
        hidden
        onChange={({ currentTarget: from }) => {
          chosen(Array.from(from.files ?? []))
          // The same one can be chosen again.
          from.value = ""
        }}
      />
      <Button
        variant="ghost"
        size="icon"
        aria-label={m.files_add()}
        className="max-md:size-11 pointer-coarse:size-11"
        onClick={() => input.current!.click()}
      >
        <Paperclip />
      </Button>
    </>
  )
}

const why: Record<Failure, () => string> = {
  big: () => m.files_big({ size: sized(biggestFile(), locale.get()) }),
  folder: m.files_folder,
  storage: m.files_storage,
  lost: m.files_lost,
}

/** What goes along with the words, over them. */
export function Attached({ draft, uploads }: { draft: string; uploads: Upload[] }) {
  return (
    <ul
      aria-label={m.files_label()}
      className="mb-2 flex max-h-[40dvh] flex-wrap gap-1.5 overflow-y-auto"
    >
      {uploads.map((u) => (
        <Going key={u.key} upload={u} remove={() => remove(draft, u.key)} />
      ))}
    </ul>
  )
}

const press = "max-md:size-11 pointer-coarse:size-11"

function Going({
  upload: { key, name, size, sent, failed, kept },
  remove: takeAway,
}: {
  upload: Upload
  remove(): void
}) {
  const shown = sized(size, locale.get())
  return (
    <li
      className={cn(
        "relative flex max-w-full min-w-0 items-center border max-md:w-full",
        failed ? "border-stuck" : "w-60",
      )}
    >
      {kept && kept.width > 0 ? (
        <img
          src={address(kept, kept.small ? "?small" : "")}
          alt=""
          className="size-11 shrink-0 bg-muted object-cover"
        />
      ) : (
        <Icon aria-hidden className="mx-3.5 size-4 shrink-0 text-muted-foreground" />
      )}
      <div className={cn("min-w-0 flex-1 py-1", kept && kept.width > 0 && "pl-2.5")}>
        <p title={name} className="label truncate text-foreground">
          {name}
        </p>
        {failed ? (
          <p role="alert" className="remark text-stuck">
            {why[failed]()}
          </p>
        ) : (
          <p className="caption truncate text-muted-foreground tabular-nums">
            {kept ? shown : m.files_uploading({ percent: Math.floor(sent * 100), size: shown })}
          </p>
        )}
      </div>
      {(failed === "storage" || failed === "lost") && (
        <Button
          variant="ghost"
          size="icon"
          aria-label={m.files_again({ name })}
          className={press}
          onClick={() => again(key)}
        >
          <RotateCw />
        </Button>
      )}
      <Button
        variant="ghost"
        size="icon"
        aria-label={m.files_remove({ name })}
        className={press}
        onClick={takeAway}
      >
        <X />
      </Button>
      {!failed && !kept && (
        <span
          aria-hidden
          className="absolute bottom-0 left-0 h-0.5 bg-working"
          style={{ width: `${sent * 100}%` }}
        />
      )}
    </li>
  )
}
