import { createFileRoute, Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft } from "lucide-react"
import type { ReactNode } from "react"

import { api } from "@/lib/agents"
import { logout, useCore } from "@/lib/core"
import { locale, theme, themes } from "@/lib/look"
import { ModelSettings } from "@/models"
import { m } from "@/paraglide/messages"
import { locales } from "@/paraglide/runtime"
import { themeNames } from "@/side"
import { Button, buttonVariants } from "@/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

export const Route = createFileRoute("/settings")({ component: Settings })

/** Each in its own words, so that it can be found from any other. */
const languages = { en: "English", "zh-Hans": "简体中文" }

function Settings() {
  const core = useCore()
  return (
    <div className="grid h-full grid-rows-[auto_minmax(0,1fr)]">
      <header className="flex h-13 items-center gap-1 border-b px-6 max-md:px-1.5">
        <Link
          to="/"
          aria-label={m.nav_back()}
          className={cn(buttonVariants({ variant: "ghost", size: "icon" }), "size-11 md:hidden")}
        >
          <ArrowLeft />
        </Link>
        <h1 className="ui-strong">{m.nav_settings()}</h1>
      </header>
      <div className="overflow-y-auto px-6 pt-7 pb-12 max-md:px-3.5 max-md:pt-5">
        <section className="mx-auto max-w-190 border bg-card">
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
          <Line label={m.settings_core()}>
            <CoreState />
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
        </section>
        {core.state === "connected" && <ModelSettings />}
      </div>
    </div>
  )
}

function Line({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="ui flex min-h-13 flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t px-4.5 py-2 first:border-t-0">
      <span>{label}</span>
      {children}
    </div>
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

function CoreState() {
  const core = useCore()
  if (core.state !== "connected") return <span className="text-stuck">{m.core_lost()}</span>
  return (
    <span>
      <span className="text-done">{m.core_connected()}</span>{" "}
      <span className="code text-muted-foreground">{core.version}</span>
    </span>
  )
}
