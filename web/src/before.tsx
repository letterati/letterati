import { Link } from "@tanstack/react-router"
import { Languages } from "lucide-react"

import { Page } from "@/first-letter"
import { MachineRow, useOwnMachine } from "@/first-machine"
import { ModelRow, useOwnModel } from "@/first-model"
import { pen, useDraft, useNext } from "@/lib/draft"
import { locale } from "@/lib/look"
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

/** What an agent needs is seen to before the first letter, as a room is made ready before
 * somebody moves in: from then on nothing but the letter is between the two. */
export function Before() {
  const id = useNext()
  const model = useOwnModel(undefined, false)
  const machine = useOwnMachine(useDraft(id) ?? {})
  return (
    <Page alone state="before" name="" status={null} corner={<Language />}>
      {({ words }) => (
        <div ref={words} className="mt-7 w-full max-w-150">
          {/* What is chosen here is everyone's, so there is nothing to keep with the letter. */}
          <ModelRow own={model} choose={() => {}} />
          <MachineRow machine={machine} choose={(to) => pen(id, to)} />
          <div className="flex justify-end border-t pt-5">
            {model.ready && machine.ready ? (
              <Link
                to="/agents/$agentId"
                params={{ agentId: id }}
                className={buttonVariants({ className: "max-md:h-11" })}
              >
                {m.first_write()}
              </Link>
            ) : (
              <Button disabled className="max-md:h-11">
                {m.first_write()}
              </Button>
            )}
          </div>
        </div>
      )}
    </Page>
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
