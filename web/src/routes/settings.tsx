import { createFileRoute } from "@tanstack/react-router"

import { logout, useCore } from "@/lib/core"
import { locale, theme, themes } from "@/lib/look"
import { type Heard, play, setSound, useSound } from "@/lib/sound"
import { Notifications } from "@/notifications"
import { languages, Options } from "@/options"
import { Card, Line, Onward, Page } from "@/page"
import { m } from "@/paraglide/messages"
import { Passkeys } from "@/passkeys"
import { Profile } from "@/profile"
import { themeNames } from "@/side"
import { Button } from "@/ui/button"

export const Route = createFileRoute("/settings")({ component: Settings })

function Settings() {
  const core = useCore()
  return (
    <Page title={m.nav_settings()} back="/">
      <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
        <Profile />
        <Card>
          <Line label={m.settings_appearance()}>
            <Options
              label={m.settings_appearance()}
              value={theme.use()}
              options={themes.map((t) => [t, themeNames[t]()])}
              onChange={theme.set}
            />
          </Line>
          <Line label={m.settings_language()}>
            <Options
              label={m.settings_language()}
              value={locale.use()}
              options={languages}
              onChange={locale.set}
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
        <Notifications />
        <Passkeys />
      </div>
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
        <Options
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
