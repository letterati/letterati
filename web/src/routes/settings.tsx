import { createFileRoute, Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"

import { api } from "@/lib/agents"
import { logout, useCore } from "@/lib/core"
import { locale, theme, themes } from "@/lib/look"
import { chime, setSound, useSound } from "@/lib/sound"
import { Card, Line, lineOf, pressable, Page } from "@/page"
import { m } from "@/paraglide/messages"
import { locales } from "@/paraglide/runtime"
import { themeNames } from "@/side"
import { Button } from "@/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

export const Route = createFileRoute("/settings")({ component: Settings })

/** Each in its own words, so that it can be found from any other. */
const languages = { en: "English", "zh-Hans": "简体中文" }

function Settings() {
  const core = useCore()
  return (
    <Page title={m.nav_settings()} back="/">
      <Card>
        <Line label={m.settings_appearance()}>
          <Choice
            label={m.settings_appearance()}
            value={theme.use()}
            options={themes.map((t) => [t, themeNames[t]()])}
            onChange={theme.set}
          />
        </Line>
        <Line label={m.settings_language()}>
          <Choice
            label={m.settings_language()}
            value={locale.use()}
            options={locales.map((l) => [l, languages[l], l])}
            onChange={(next) => {
              locale.set(next)
              // The agents are told in this language what they can do. If
              // that fails, they go on in the one they had.
              api.setLanguage({ language: next }).catch(() => {})
            }}
          />
        </Line>
        <Line label={m.settings_sound()} note={m.settings_sound_note()}>
          <span className="ml-auto flex gap-3">
            <Button variant="outline" className="max-md:h-11" onClick={() => void chime()}>
              {m.settings_sound_play()}
            </Button>
            <Choice
              label={m.settings_sound()}
              value={useSound() ? "on" : "off"}
              options={[
                ["on", m.settings_sound_on()],
                ["off", m.settings_sound_off()],
              ]}
              onChange={(next) => setSound(next === "on")}
            />
          </span>
        </Line>
        <Line label={m.settings_login()}>
          <Button
            variant="outline"
            className="max-md:h-11"
            disabled={core.state !== "connected"}
            onClick={() => void logout()}
          >
            {m.settings_logout()}
          </Button>
        </Line>
        <Link to="/admin" className={cn(lineOf, pressable)}>
          {m.nav_admin()}
          <ChevronRight className="size-4 text-muted-foreground" />
        </Link>
      </Card>
    </Page>
  )
}

function Choice<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: T
  options: (readonly [value: T, name: string, lang?: string])[]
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
