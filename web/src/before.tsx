import { Logo } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { Check, Languages } from "lucide-react"
import { useId, useRef } from "react"

import { ToSettings } from "@/first-letter"
import { Connect, useConnecting, useOwnModel } from "@/first-model"
import { useNext } from "@/lib/draft"
import { locale } from "@/lib/look"
import { chooseChat, firstOf, modelProviders, providerName, useModels } from "@/lib/models"
import { providerMarks } from "@/marks"
import { ModelPicker, Offers } from "@/models"
import { languages } from "@/options"
import { m } from "@/paraglide/messages"
import { Button, buttonVariants } from "@/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"

/** Without a model there is nobody to write to, so one is connected before the first
 * letter. That is between the user and Letterati, and looks like the page where one logs
 * in: there is no portrait and no light yet. All else an agent can be given once it is
 * there. */
export function Before() {
  const id = useId()
  const agentId = useNext()
  const box = useRef<HTMLDivElement>(null)
  const { data, error } = useModels()
  const { ready } = useOwnModel(undefined, false)
  const connected = modelProviders(data)
  const some = connected.length > 0
  const connecting = useConnecting(box, chooseChat)
  return (
    <div className="h-full overflow-y-auto">
      <div className="absolute top-5 right-5 z-10 flex items-center gap-1 max-md:top-2 max-md:right-2">
        <Language />
        <ToSettings />
      </div>
      <div className="grid grid-cols-[minmax(0,32rem)] justify-center px-6 pt-[22vh] pb-14 max-md:px-4 max-md:pt-24">
        <div ref={box} className="grid grid-cols-[minmax(0,1fr)] gap-7">
          <Logo kind="lockup" height={30} dot={false} />
          <div className="grid gap-2">
            <h1 className="heading-2">{m.first_connect()}</h1>
            <p className="ui text-pretty text-muted-foreground">{m.first_connect_text()}</p>
          </div>
          {error && !data && <p className="ui text-stuck">{m.models_failed()}</p>}
          {connecting.open && (
            <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
              <Connect connected={connecting.connected} named={connecting.named} />
              {some && (
                <Button
                  variant="ghost"
                  className="-ml-2.5 justify-self-start text-muted-foreground max-md:h-11"
                  onClick={connecting.stop}
                >
                  {m.provider_not_now()}
                </Button>
              )}
            </div>
          )}
          {some && !connecting.open && (
            <>
              <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
                <div className="flex items-start justify-between gap-4">
                  <ul className="grid min-w-0 gap-1">
                    {connected.map((of) => (
                      <li key={of} className="ui flex min-h-8 items-center gap-3 max-md:min-h-11">
                        <span className="text-foreground/80 [&>svg]:size-5">
                          {providerMarks[of] ?? providerMarks.compatible}
                        </span>
                        <span className="truncate">{providerName(of)}</span>
                        <span className="remark flex shrink-0 items-center gap-1 text-done">
                          <Check className="size-4" />
                          {m.provider_connected()}
                        </span>
                      </li>
                    ))}
                  </ul>
                  <Button
                    variant="ghost"
                    className="-mr-2.5 text-muted-foreground max-md:h-11"
                    onClick={connecting.start}
                  >
                    {m.first_other_model()}
                  </Button>
                </div>
                <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
                  <ModelPicker
                    id={id}
                    stacked
                    chosen={firstOf(data)}
                    choose={(to) => to && chooseChat(to)}
                    label={
                      <label htmlFor={id} className="ui-strong">
                        {m.first_default_model()}
                      </label>
                    }
                  />
                  <Offers />
                </div>
              </div>
              {ready && (
                <Link
                  to="/agents/$agentId"
                  params={{ agentId }}
                  className={buttonVariants({ className: "h-10 max-md:h-11" })}
                >
                  {m.first_write()}
                </Link>
              )}
            </>
          )}
        </div>
      </div>
    </div>
  )
}

/** Whoever does not read the one that the browser asks for finds their own here. */
function Language() {
  const now = locale.use()
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={<Button variant="ghost" className="text-muted-foreground max-md:h-11" />}
      >
        <Languages />
        <span className="sr-only">{m.settings_language()}</span>
        {languages.find(([of]) => of === now)?.[1]}
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-auto min-w-36">
        <DropdownMenuRadioGroup value={now} onValueChange={locale.set}>
          {languages.map(([of, name]) => (
            <DropdownMenuRadioItem
              key={of}
              value={of}
              lang={of}
              closeOnClick
              className="max-md:min-h-11"
            >
              {name}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
