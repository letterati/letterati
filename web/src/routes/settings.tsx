import { createFileRoute } from "@tanstack/react-router"

import { api } from "@/lib/agents"
import { logout, useCore } from "@/lib/core"
import { locale, theme, themes } from "@/lib/look"
import { type Heard, play, setSound, useSound } from "@/lib/sound"
import { Card, Line, Onward, Page } from "@/page"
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
        <SoundLine
          of="messages"
          sounds={["message"]}
          label={m.settings_sound_messages()}
          note={m.settings_sound_messages_note()}
        />
        <SoundLine
          of="codingAgents"
          sounds={["done", "needsUser"]}
          label={m.settings_sound_coding_agents()}
          note={m.settings_sound_coding_agents_note()}
        />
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
        <Onward to="/admin" label={m.nav_admin()} />
      </Card>
    </Page>
  )
}

/** Turns the sounds for something on in this browser, and has them heard. */
function SoundLine({
  of,
  sounds,
  label,
  note,
}: {
  of: Heard
  sounds: Parameters<typeof play>[0][]
  label: string
  note: string
}) {
  const on = useSound(of)
  async function listen() {
    // oxlint-disable-next-line no-await-in-loop -- one after another
    for (const sound of sounds) await play(sound)
  }
  return (
    <Line label={label} note={note}>
      <span className="ml-auto flex gap-3">
        {on && (
          <Button variant="outline" className="max-md:h-11" onClick={() => void listen()}>
            {m.settings_sound_play()}
          </Button>
        )}
        <Choice
          label={label}
          value={on ? "on" : "off"}
          options={[
            ["on", m.settings_sound_on()],
            ["off", m.settings_sound_off()],
          ]}
          onChange={(next) => {
            setSound(of, next === "on")
            if (next === "on") void listen()
          }}
        />
      </span>
    </Line>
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
