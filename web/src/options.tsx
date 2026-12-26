import { locales } from "@/paraglide/runtime"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** Each in its own words, so that it can be found from any other. */
const names = { en: "English", "zh-Hans": "简体中文" }

/** The languages there are, for the pages and for what an agent is told. */
export const languages = locales.map((l) => [l, names[l], l] as const)

/** A few that exclude each other, side by side. */
export function Options<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: T
  options: readonly (readonly [value: T, name: string, lang?: string])[]
  onChange(value: T): void
}) {
  return (
    <ToggleGroup
      aria-label={label}
      variant="outline"
      value={[value]}
      // Pressing the chosen one again would leave none.
      onValueChange={([next]) => next && onChange(next as T)}
    >
      {options.map(([v, name, lang]) => (
        <ToggleGroupItem key={v} value={v} lang={lang} className="max-md:h-11">
          {name}
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )
}
