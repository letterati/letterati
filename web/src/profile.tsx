import { useMutation } from "@tanstack/react-query"
import { type ReactNode, type SubmitEvent, useId, useMemo, useState } from "react"

import { YourAvatar } from "@/avatar"
import { changeProfile, useProfile } from "@/lib/profile"
import { zone as here } from "@/lib/talk"
import { Why } from "@/models"
import { Card, lineOf } from "@/page"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/ui/combobox"
import { Input } from "@/ui/input"
import { Textarea } from "@/ui/textarea"
import type { Profile as About } from "@rpc/letterati/v1/profile_pb"

/** As the core counts it. */
const longestName = 60
const longestBio = 160

/** What the user says of themselves, for every agent to read. */
export function Profile() {
  const profile = useProfile()
  return (
    <Card>
      <YourAvatar name={profile?.name ?? ""} />
      <Name now={profile} />
      <Bio now={profile} />
      <Home now={profile} />
    </Card>
  )
}

function Name({ now }: { now?: About }) {
  const id = useId()
  const [text, setText] = useState<string>()
  const name = text ?? now?.name ?? ""
  return (
    <Row
      id={id}
      label={m.profile_name()}
      changed={!!now && name.trim() !== now.name}
      save={async () => {
        await changeProfile({ name })
        setText(undefined)
      }}
    >
      <Input
        id={id}
        value={name}
        maxLength={longestName}
        disabled={!now}
        autoComplete="name"
        className="w-72 min-w-0 max-md:h-11 max-md:flex-1"
        onChange={(e) => setText(e.target.value)}
      />
    </Row>
  )
}

function Bio({ now }: { now?: About }) {
  const id = useId()
  const [text, setText] = useState<string>()
  const bio = text ?? now?.bio ?? ""
  return (
    <Row
      id={id}
      label={m.profile_bio()}
      note={m.profile_bio_note()}
      changed={!!now && bio.trim() !== now.bio}
      save={async () => {
        await changeProfile({ bio })
        setText(undefined)
      }}
    >
      <Textarea
        id={id}
        value={bio}
        maxLength={longestBio}
        disabled={!now}
        aria-describedby={`${id}-note`}
        className="w-72 min-w-0 max-md:flex-1"
        onChange={(e) => setText(e.target.value)}
      />
    </Row>
  )
}

interface Zone {
  value: string
  label: string
}
const zoneOf = (value: string): Zone => ({ value, label: value.replaceAll("_", " ") })

/** Until it is set, the zone of this browser is proposed. */
function Home({ now }: { now?: About }) {
  const id = useId()
  const [chosen, setChosen] = useState<string>()
  const zone = chosen ?? (now?.homeTimeZone || here)
  const [text, setText] = useState<string>()
  // The one that is set may go by an older name than the browser has for it.
  const zones = useMemo(
    () => [...new Set([zone, ...Intl.supportedValuesOf("timeZone")])].toSorted().map(zoneOf),
    [zone],
  )
  return (
    <Row
      id={id}
      label={m.profile_zone()}
      changed={!!now && zone !== now.homeTimeZone}
      save={async () => {
        await changeProfile({ homeTimeZone: zone })
        setChosen(undefined)
      }}
    >
      <Combobox
        items={zones}
        value={now ? zoneOf(zone) : null}
        // Emptying the field is how one starts to search, not a choice.
        onValueChange={(next: Zone | null) => next && setChosen(next.value)}
        inputValue={text ?? (now ? zoneOf(zone).label : "")}
        onInputValueChange={(next, { reason }) =>
          setText(reason === "input-change" || reason === "input-clear" ? next : undefined)
        }
        onOpenChange={(open) => !open && setText(undefined)}
        autoHighlight
        isItemEqualToValue={(a: Zone, b: Zone) => a.value === b.value}
      >
        <ComboboxInput id={id} disabled={!now} className="w-72 min-w-0 max-md:h-11 max-md:flex-1" />
        <ComboboxContent>
          <ComboboxEmpty>{m.profile_no_zone()}</ComboboxEmpty>
          <ComboboxList>
            {(item: Zone) => (
              <ComboboxItem key={item.value} value={item} className="max-md:min-h-11">
                {item.label}
              </ComboboxItem>
            )}
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
    </Row>
  )
}

/** One thing, saved by itself. */
function Row({
  id,
  label,
  note,
  changed,
  save,
  children,
}: {
  id: string
  label: string
  note?: string
  changed: boolean
  save(): Promise<void>
  children: ReactNode
}) {
  const saving = useMutation({ mutationFn: save })
  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (changed) saving.mutate()
  }
  return (
    <form onSubmit={submit} className="border-t first:border-t-0">
      <div className={lineOf}>
        <div className="grid min-w-0 gap-0.5">
          <label htmlFor={id}>{label}</label>
          {note && (
            <span id={`${id}-note`} className="remark text-pretty text-muted-foreground">
              {note}
            </span>
          )}
        </div>
        <div className="flex min-w-0 items-center gap-2 max-md:w-full">
          {changed && (
            <Button
              type="submit"
              className="max-md:order-1 max-md:h-11"
              disabled={saving.isPending}
            >
              {m.space_save()}
            </Button>
          )}
          {children}
        </div>
      </div>
      {saving.error && (
        <div className="px-4.5 pb-3.5">
          <Why reason={{ text: m.models_failed() }} />
        </div>
      )}
    </form>
  )
}
