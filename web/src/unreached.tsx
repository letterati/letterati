import { Logo } from "@letterati/react"

import { m } from "@/paraglide/messages"

/** Stands in for a page that was opened while Letterati does not answer: there is nothing of
 * it to show yet. It goes by itself. */
export const Unreached = () => (
  <main className="grid min-h-dvh grid-cols-[minmax(0,24rem)] content-center justify-center p-6">
    <div className="grid gap-7">
      <Logo kind="lockup" height={30} dot={false} />
      <div className="grid gap-3" role="alert">
        <h1 className="heading-2">{m.core_lost()}</h1>
        <p className="ui text-pretty text-muted-foreground">{m.core_lost_text()}</p>
      </div>
    </div>
  </main>
)
