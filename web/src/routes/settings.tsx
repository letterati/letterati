import { createFileRoute } from "@tanstack/react-router"

import { logout, useCore } from "@/lib/core"
import { locale, theme, themes } from "@/lib/look"
import { chime, setSound, useSound } from "@/lib/sound"
import { languages, Options } from "@/options"
import { Card, Line, Onward, Page } from "@/page"
import { m } from "@/paraglide/messages"
import { themeNames } from "@/side"
import { Button } from "@/ui/button"

export const Route = createFileRoute("/settings")({ component: Settings })

function Settings() {
  const core = useCore()
  return (
    <Page title={m.nav_settings()} back="/">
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
        <Line label={m.settings_sound()} note={m.settings_sound_note()}>
          <span className="ml-auto flex gap-3">
            <Button variant="outline" className="max-md:h-11" onClick={() => void chime()}>
              {m.settings_sound_play()}
            </Button>
            <Options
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
        <Onward to="/admin" label={m.nav_admin()} />
      </Card>
    </Page>
  )
}
