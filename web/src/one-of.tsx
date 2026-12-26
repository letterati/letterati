import { ChevronDown } from "lucide-react"

import { Button } from "@/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"

/** Shows what is chosen of a few, and opens to choose another. What it is about is only
 * said to a screen reader: it stands where that is plain to see. */
export function OneOf({
  label,
  value,
  choices,
  choose,
}: {
  label: string
  value: string
  choices: [value: string, name: string][]
  choose(value: string): void
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            variant="ghost"
            className="min-w-0 shrink gap-1.5 px-2 font-normal max-md:h-11 pointer-coarse:h-11"
          />
        }
      >
        <span className="sr-only">{label}</span>
        <span className="truncate">{choices.find(([one]) => one === value)?.[1]}</span>
        <ChevronDown className="size-3.5 text-muted-foreground" />
      </DropdownMenuTrigger>
      <DropdownMenuContent className="w-auto max-w-72 min-w-40">
        <DropdownMenuRadioGroup value={value} onValueChange={choose}>
          {choices.map(([one, name]) => (
            <DropdownMenuRadioItem
              key={one}
              value={one}
              closeOnClick
              className="pointer-coarse:min-h-11"
            >
              <span className="truncate">{name}</span>
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
