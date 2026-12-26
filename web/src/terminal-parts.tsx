import { useState } from "react"

import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle } from "@/ui/dialog"

/** Makes the text of a terminal smaller and larger, within a menu that stays open. */
export const FontSize = ({ zoom }: { zoom(by: 1 | -1): void }) => (
  <div className="flex items-center gap-1 px-1.5 py-1">
    <span className="ui flex-1">{m.terminal_font()}</span>
    <Button
      variant="outline"
      size="icon-sm"
      aria-label={m.terminal_font_smaller()}
      className="pointer-coarse:size-11"
      onClick={() => zoom(-1)}
    >
      A−
    </Button>
    <Button
      variant="outline"
      size="icon-sm"
      aria-label={m.terminal_font_larger()}
      className="pointer-coarse:size-11"
      onClick={() => zoom(1)}
    >
      A+
    </Button>
  </div>
)

/** Asks before something that cannot be brought back, and says when it did not work. */
export function Confirm({
  open,
  title,
  text,
  quote,
  yes,
  failed,
  act,
  done,
  close,
}: {
  open: boolean
  title: string
  text?: string
  /** What it is about, as it is. */
  quote?: string
  yes: string
  failed?: string
  act(): Promise<unknown>
  done?(): void
  close(): void
}) {
  const [busy, setBusy] = useState(false)
  const [broken, setBroken] = useState(false)
  // What it says stays while it closes.
  const [said, setSaid] = useState({ title, quote })
  if (open && (said.title !== title || said.quote !== quote)) setSaid({ title, quote })
  function leave() {
    setBroken(false)
    close()
  }
  async function go() {
    setBusy(true)
    setBroken(false)
    try {
      await act()
      close()
      done?.()
    } catch {
      setBroken(true)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open={open} onOpenChange={(to) => !to && !busy && leave()}>
      <DialogContent showCloseButton={false} className="grid-cols-[minmax(0,1fr)]">
        <DialogTitle className="ui-strong text-pretty wrap-anywhere">{said.title}</DialogTitle>
        {text && (
          <DialogDescription className="ui -mt-2 text-pretty text-muted-foreground">
            {text}
          </DialogDescription>
        )}
        {said.quote !== undefined && (
          <pre className="code max-h-48 overflow-auto bg-muted px-3 py-2 break-all whitespace-pre-wrap">
            {said.quote}
          </pre>
        )}
        {broken && failed && (
          <p role="alert" className="ui text-pretty text-stuck">
            {failed}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <DialogClose
            render={<Button variant="ghost" className="pointer-coarse:h-11" />}
            disabled={busy}
          >
            {m.space_leave()}
          </DialogClose>
          <Button
            variant={failed ? "destructive" : "default"}
            className="pointer-coarse:h-11"
            disabled={busy}
            onClick={() => void go()}
          >
            {yes}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  )
}
