import { type MessageInitShape } from "@bufbuild/protobuf"
import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { useState } from "react"

import { Column, WithPast } from "@/columns"
import { Group, Heading, Listed, Past, Thing, type View, Which } from "@/kept"
import { gist, glimpse, textOf } from "@/lib/changes"
import { transport } from "@/lib/core"
import { groupName } from "@/lib/groups"
import { platformName } from "@/lib/im"
import { Article } from "@/markdown"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { link } from "@/timeline"
import { Compared } from "@/versions"
import {
  type ListMemoriesResponse,
  type ListMemoryVersionsRequestSchema,
  type Memory,
  MemoryService,
  type MemoryVersion,
} from "@rpc/letterati/v1/memory_pb"

const api = createClient(MemoryService, transport)

type Of = MessageInitShape<typeof ListMemoryVersionsRequestSchema>["of"]

/** One of the things an agent keeps, by what the address calls it. */
interface Kept {
  key: string
  of: Of
  name: string
  note?: string
  /** As it is now. */
  memory: Memory
}

const note = (memory: Memory): Kept => ({
  key: `note/${memory.name}`,
  of: { case: "name", value: memory.name },
  name: memory.name,
  memory,
})

/** In the order they stand in: its own two, the notes, those about others and what is gone. */
function sorted(all: ListMemoriesResponse) {
  const own: Kept[] = []
  if (all.private)
    own.push({
      key: "private",
      of: { case: undefined },
      name: m.memory_private(),
      memory: all.private,
    })
  if (all.public)
    own.push({
      key: "public",
      of: { case: "public", value: true },
      name: m.public_memory(),
      memory: all.public,
    })
  const groups: [title: string, these: Kept[]][] = [
    [m.memory_notes(), all.notes.map(note)],
    [
      m.memory_people(),
      all.people.map(({ personId, name, handle, platform, memory }) => ({
        key: `person/${personId}`,
        of: { case: "personId", value: personId },
        name,
        note: [handle && `@${handle}`, platformName(platform)].filter(Boolean).join(" · "),
        memory: memory!,
      })),
    ],
    [
      m.memory_groups(),
      all.groups.map((one) => ({
        key: `group/${one.groupId}`,
        of: { case: "groupId", value: one.groupId },
        name: groupName(one),
        note: platformName(one.platform),
        memory: one.memory!,
      })),
    ],
    [m.memory_gone(), all.gone.map(note)],
  ]
  return { own, groups: groups.filter(([, these]) => these.length > 0) }
}

/** What an agent keeps for itself, to look at and not to change. */
export function AgentMemory({
  agentId,
  chosen,
  version,
}: {
  agentId: string
  /** What is open, as `Kept` has it, and which version of that. */
  chosen?: string
  version?: number
}) {
  const { data, error, refetch } = useQuery({
    queryKey: ["memory", agentId],
    queryFn: ({ signal }) => api.listMemories({ agentId }, { signal }),
  })
  // It stays as it is while one goes from version to version.
  const [view, setView] = useState<View>()
  if (!data)
    return (
      error && (
        <div className="lg:p-4.5">
          <ReadFailed again={refetch} />
        </div>
      )
    )
  const { own, groups } = sorted(data)
  const all = [...own, ...groups.flatMap(([, these]) => these)]
  const open = all.find(({ key }) => key === chosen) ?? all[0]
  if (!open)
    return <p className="ui text-muted-foreground lg:px-4.5 lg:py-3.5">{m.memory_empty()}</p>
  const thing = (one: Kept) => (
    <Thing
      key={one.key}
      to={{ to: ".", search: { of: one.key } }}
      name={one.name}
      note={one.note}
      at={one.memory.at}
      chosen={one === open}
    >
      {gist(one.memory.text)}
    </Thing>
  )
  return (
    <WithPast>
      <Listed label={m.memory_title()}>
        {own.map(thing)}
        {groups.map(([title, these]) => (
          <Group key={title} title={title}>
            {these.map(thing)}
          </Group>
        ))}
      </Listed>
      <One
        key={open.key}
        agentId={agentId}
        kept={open}
        version={version}
        view={view}
        setView={setView}
      />
    </WithPast>
  )
}

function One({
  agentId,
  kept: { key, of, name, memory },
  version,
  view,
  setView,
}: {
  agentId: string
  kept: Kept
  version?: number
  view?: View
  setView(view: View): void
}) {
  const { data, error, refetch } = useQuery({
    // There are others once there is a newer one.
    queryKey: ["memory", agentId, key, memory.version],
    queryFn: ({ signal }) => api.listMemoryVersions({ agentId, of }, { signal }),
  })
  const versions = data?.versions ?? []
  const [last, before] = versions
  // Of a note that is gone one comes to read what it was.
  const gone = of?.case === "name" && !memory.text
  const chosen = versions.find((v) => v.memory!.version === version) ?? ((gone && before) || last)
  const is = chosen?.memory ?? memory
  const changed = is.version > 1
  const shown = !changed ? "whole" : (view ?? (version === undefined ? "whole" : "changes"))
  const text = chosen ? textOf(chosen.changes) : memory.text
  return (
    <>
      <Column
        // Each is read from its beginning.
        key={is.version}
        place={2}
        label={name}
        className="max-lg:border max-lg:bg-card"
        head={
          <Heading name={name} view={changed ? shown : undefined} setView={setView}>
            <Which version={is.version} at={is.at} />
            {is.byUser && <span>{m.version_by_you()}</span>}
            {is.step > 0n && (
              <Link
                to="/admin/agents/$agentId/timeline"
                params={{ agentId }}
                search={{ step: Number(is.step) }}
                className={link}
              >
                {m.contexts_in_timeline()}
              </Link>
            )}
          </Heading>
        }
      >
        <div className="px-4.5 py-3.5">
          {error && !data ? (
            <ReadFailed again={refetch} />
          ) : shown === "changes" && chosen ? (
            <div className="ui max-w-[46em] wrap-anywhere">
              <Compared pieces={chosen.changes} lines />
            </div>
          ) : text ? (
            <Article>{text}</Article>
          ) : (
            data && <p className="ui text-muted-foreground">{m.memory_blank()}</p>
          )}
        </div>
      </Column>
      <Past
        versions={versions}
        of={(v) => v.memory!}
        chosen={is.version}
        to={(v) => ({ to: ".", search: { of: key, version: v } })}
      >
        {(v) => <Changed of={v} />}
      </Past>
    </>
  )
}

/** The first thing that a version changed. */
function Changed({ of: { memory, changes } }: { of: MemoryVersion }) {
  const { was, now } = glimpse(changes)
  return (
    <>
      {memory!.byUser && <span className="label text-muted-foreground">{m.version_by_you()}</span>}
      {was && <del className="truncate text-removed">{was}</del>}
      {now && (
        <ins
          className={
            memory!.version > 1
              ? "truncate text-added no-underline"
              : "truncate text-muted-foreground no-underline"
          }
        >
          {now}
        </ins>
      )}
    </>
  )
}
