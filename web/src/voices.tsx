import { Play, Square } from "lucide-react"
import { useEffect, useRef, useState } from "react"

import { looking, State, Why } from "@/models"
import { providerName, type Reason, useChange, useModels } from "@/lib/models"
import {
  brieflyOf,
  type Chosen,
  hasUnlisted,
  hear,
  keyOf,
  mostVoices,
  setVoices,
  speakers,
  target,
  useVoices,
  voiceReason,
} from "@/lib/voices"
import { Ordered } from "@/ordered"
import { Card, Onward, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { GetModelsResponse } from "@rpc/letterati/v1/models_pb"
import { Button } from "@/ui/button"
import {
  Combobox,
  ComboboxCollection,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxGroup,
  ComboboxInput,
  ComboboxItem,
  ComboboxLabel,
  ComboboxList,
} from "@/ui/combobox"

/** The voices with which an agent speaks aloud, in the order in which they are taken. */
export function VoicesPart({ agent }: { agent: Agent }) {
  const { data, error, refetch } = useModels(looking)
  if (!data)
    return error ? (
      <Part title={m.voices_title()}>
        <ReadFailed again={refetch} />
      </Part>
    ) : null
  const from = speakers(data)
  const { voices } = agent
  return (
    <Part title={m.voices_title()}>
      {voices.length !== 1 && (
        <p className="remark text-pretty text-muted-foreground">
          {voices.length > 0 ? m.voices_rule() : m.voices_none()}
        </p>
      )}
      <Card>
        {from.length === 0 && (
          <Onward to="/admin/providers" label={m.use_speech()}>
            {m.models_none()}
          </Onward>
        )}
        {(from.length > 0 || voices.length > 0) && (
          <Ordered<Chosen>
            list={voices}
            save={(to) => setVoices(agent.id, to)}
            keyOf={keyOf}
            nameOf={(of) => of.name}
            most={mostVoices}
            full={m.voices_full({ count: mostVoices })}
            renderRow={(of, placed) => <One of={of} line={placed} agent={agent.id} all={data} />}
            renderAdd={
              from.length > 0
                ? (id, placed, add) => <Add id={id} from={from} has={placed} add={add} />
                : undefined
            }
            renderWhy={(why) => <Why reason={voiceReason(why)} />}
          />
        )}
      </Card>
    </Part>
  )
}

/** One of them, to be heard. */
function One({
  of,
  line,
  agent,
  all,
}: {
  of: Chosen
  line: Chosen[]
  agent: string
  all: GetModelsResponse
}) {
  const [state, setState] = useState<"asked" | "heard">()
  const [why, setWhy] = useState<Reason>()
  const until = useRef<AbortController>(undefined)
  useEffect(() => () => until.current?.abort(), [])

  async function press() {
    if (state) return until.current?.abort()
    const mine = new AbortController()
    until.current = mine
    setWhy(undefined)
    setState("asked")
    try {
      await hear(agent, of, mine, () => setState("heard"))
    } catch (error) {
      setWhy(voiceReason(error))
    }
    setState(undefined)
  }

  return (
    <>
      <div className="min-w-0 flex-1">
        <p className="ui wrap-anywhere">{of.name}</p>
        <div className="flex flex-wrap gap-x-3">
          <p className="caption text-muted-foreground">{providerName(of.provider)}</p>
          {state === "asked" ? (
            <output className="caption text-muted-foreground">{m.voices_making()}</output>
          ) : (
            !why && (
              <State of={target(of)} line={line.map(target)} waits all={all} say={brieflyOf} />
            )
          )}
        </div>
        {why && <Why reason={why} />}
      </div>
      <Button
        variant="ghost"
        size="icon"
        aria-label={state ? m.voices_stop({ name: of.name }) : m.voices_play({ name: of.name })}
        className="text-muted-foreground max-md:size-11"
        onClick={() => void press()}
      >
        {state ? <Square /> : <Play />}
      </Button>
    </>
  )
}

/** One of a list. What is typed says nothing about itself. */
type Offered = Chosen & { about?: string }

/** Chooses one more, from those of the user's accounts. A provider may have others, and what
 * is typed can be chosen as the id of one. */
function Add({
  id,
  from,
  has,
  add,
}: {
  id: string
  from: string[]
  has: Chosen[]
  add(one: Chosen): Promise<void>
}) {
  const offers = useVoices(from)
  const [text, setText] = useState("")
  const choose = useChange(async (one: Chosen) => {
    await add(one)
    setText("")
  })
  const typed = text.trim()
  const isNew = (one: Chosen) => !has.some((other) => keyOf(other) === keyOf(one))
  const groups = offers
    .map(({ provider, data = [] }) => {
      const items: Offered[] = data.filter(isNew)
      const typedOne = { provider, id: typed, name: typed }
      const unlisted =
        typed &&
        hasUnlisted(provider) &&
        !/\s/.test(typed) &&
        isNew(typedOne) &&
        !data.some((one) => one.id === typed || one.name === typed)
      return { value: provider, items: unlisted ? [...items, typedOne] : items }
    })
    .filter((group) => group.items.length)
  return (
    <>
      <div className="ui flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <label htmlFor={id}>{m.voices_add()}</label>
        <Combobox
          items={groups}
          value={null}
          onValueChange={(next: Chosen | null) => next && !choose.isPending && choose.mutate(next)}
          itemToStringLabel={(one: Chosen) => one.name}
          inputValue={choose.isPending ? choose.variables.name : text}
          onInputValueChange={(next, { reason: why }) =>
            setText(why === "input-change" || why === "input-clear" ? next : "")
          }
          // A market voice is found by its id, too.
          filter={(one: Offered, query) =>
            `${one.name}\n${one.id}\n${one.about}`
              .toLowerCase()
              .includes(query.trim().toLowerCase())
          }
          autoHighlight
        >
          <ComboboxInput
            id={id}
            placeholder={from.some(hasUnlisted) ? m.voices_choose_or_type() : m.voices_choose()}
            className="w-72 min-w-0 max-md:h-11 max-md:w-full"
          />
          <ComboboxContent>
            <ComboboxEmpty>
              {offers.some((o) => o.isPending)
                ? m.voices_loading()
                : from.some(hasUnlisted)
                  ? m.voices_type()
                  : m.voices_no_match()}
            </ComboboxEmpty>
            <ComboboxList>
              {(group: (typeof groups)[number]) => (
                <ComboboxGroup key={group.value} items={group.items}>
                  <ComboboxLabel>{providerName(group.value)}</ComboboxLabel>
                  <ComboboxCollection>
                    {(one: Offered) => (
                      <ComboboxItem key={keyOf(one)} value={one} className="max-md:min-h-11">
                        <span className="min-w-0 wrap-anywhere">{one.name}</span>
                        {one.about && (
                          <span className="caption text-muted-foreground">{one.about}</span>
                        )}
                      </ComboboxItem>
                    )}
                  </ComboboxCollection>
                </ComboboxGroup>
              )}
            </ComboboxList>
          </ComboboxContent>
        </Combobox>
      </div>
      {offers.map(
        (o) => o.error && !o.data && <Why key={o.provider} reason={voiceReason(o.error)} />,
      )}
      {choose.error && <Why reason={voiceReason(choose.error)} />}
    </>
  )
}
