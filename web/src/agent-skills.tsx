import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { cn } from "cn"
import { Download } from "lucide-react"
import { useState } from "react"

import { Column, WithPast } from "@/columns"
import { Group, Heading, Listed, Past, Thing, type View, Which } from "@/kept"
import { transport } from "@/lib/core"
import { address, sized } from "@/lib/files"
import { locale } from "@/lib/look"
import { body, skillsProblem } from "@/lib/skill"
import { when } from "@/lib/when"
import { Article } from "@/markdown"
import { lineOf, pressable } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { Compared } from "@/versions"
import {
  type ListSkillsResponse,
  ListSkillsResponse_Problem as Problem,
  type RefusedSkill,
  RefusedSkill_Reason as Reason,
  type Skill,
  type SkillFile,
  type SkillFileChange,
  SkillFileChange_Kind as Kind,
  SkillService,
  type SkillVersion,
} from "@rpc/letterati/v1/skills_pb"

const api = createClient(SkillService, transport)

/** The ways of doing things that an agent wrote down for itself, to look at and
 * not to change. */
export function AgentSkills({
  agentId,
  chosen,
  version,
}: {
  agentId: string
  /** The name of the one that is open, and which version of it. */
  chosen?: string
  version?: number
}) {
  const { data, error, refetch } = useQuery({
    queryKey: ["skills", agentId],
    queryFn: ({ signal }) => api.listSkills({ agentId }, { signal }),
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
  const all = [...data.skills, ...data.gone]
  const open = all.find(({ name }) => name === chosen) ?? all[0]
  if (!open && data.refused.length === 0)
    return (
      <WithPast head={<Synced of={data} />}>
        <p className="ui text-pretty text-muted-foreground lg:col-span-full lg:px-4.5 lg:py-3">
          {m.skills_none()}
        </p>
      </WithPast>
    )
  const thing = (one: Skill) => (
    <Thing
      key={one.name}
      to={{ to: ".", search: { skill: one.name } }}
      name={one.name}
      at={one.at}
      chosen={one === open}
    >
      {one.description}
    </Thing>
  )
  return (
    <WithPast head={<Synced of={data} />}>
      <Listed label={m.skills_title()}>
        {data.refused.length > 0 && (
          <Group title={m.skills_refused()}>
            {data.refused.map((r) => (
              <div key={r.name} className="ui grid gap-0.5 border-b px-4.5 py-2.5 wrap-anywhere">
                <span className="ui-strong">{r.name}</span>
                <span className="text-pretty text-caution">{why(r, data)}</span>
                {r.since && (
                  <span className="label text-muted-foreground">
                    {m.skills_since({ when: when(timestampMs(r.since)) })}
                  </span>
                )}
              </div>
            ))}
          </Group>
        )}
        {data.refused.length > 0 && data.skills.length > 0 ? (
          <Group title={m.skills_kept()}>{data.skills.map(thing)}</Group>
        ) : (
          data.skills.map(thing)
        )}
        {data.skills.length === 0 && (
          <p className="ui px-4.5 py-3 text-pretty text-muted-foreground">{m.skills_none()}</p>
        )}
        {data.gone.length > 0 && <Group title={m.skills_gone()}>{data.gone.map(thing)}</Group>}
      </Listed>
      {open && (
        <One
          key={open.name}
          agentId={agentId}
          latest={open}
          version={version}
          view={view}
          setView={setView}
        />
      )}
    </WithPast>
  )
}

/** How the last look at the machine went. A machine that is away is as it should
 * be, and one that is slow may be in time the next time; only what somebody has to
 * put right is told as that. */
function Synced({ of }: { of: ListSkillsResponse }) {
  const stuck = [Problem.STORAGE, Problem.MACHINE, Problem.FAILED].includes(of.problem)
  return (
    <div className="ui flex flex-wrap gap-x-4 gap-y-0.5 text-pretty lg:border-b lg:px-4.5 lg:py-3">
      {of.hasHome ? (
        <>
          {of.problem !== Problem.UNSPECIFIED && (
            <p className={stuck ? "text-stuck" : "text-muted-foreground"}>
              {skillsProblem(of.problem)}
            </p>
          )}
          <p className="text-muted-foreground">
            {of.doneAt ? m.skills_done({ when: when(timestampMs(of.doneAt)) }) : m.skills_never()}
          </p>
        </>
      ) : (
        <p className="text-muted-foreground">{m.skills_no_home()}</p>
      )}
    </div>
  )
}

const count = (n: number) => n.toLocaleString(locale.get())

function why({ reason, detail }: RefusedSkill, most: ListSkillsResponse) {
  switch (reason) {
    case Reason.NAME:
      return m.skills_why_name()
    case Reason.LINK:
      return detail ? m.skills_why_link_in({ detail }) : m.skills_why_link()
    case Reason.NO_MANIFEST:
      return m.skills_why_manifest()
    case Reason.FRONT:
      return detail ? m.skills_why_yaml({ detail }) : m.skills_why_front()
    case Reason.OTHER_NAME:
      return m.skills_why_other({ detail })
    case Reason.UNDESCRIBED:
      return m.skills_why_undescribed()
    case Reason.LONG:
      return m.skills_why_long({ max: count(most.maxDescription) })
    case Reason.MANY:
      return m.skills_why_many({ max: count(most.maxEntries) })
    case Reason.BIG:
      return m.skills_why_big({ max: sized(Number(most.maxBytes), locale.get()) })
    case Reason.FULL:
      return m.skills_why_full({ max: count(most.maxSkills) })
    case Reason.NOT_PUT_BACK:
      return m.skills_why_back()
    default:
      return m.skills_why_unreadable({ detail })
  }
}

function One({
  agentId,
  latest,
  version,
  view,
  setView,
}: {
  agentId: string
  latest: Skill
  version?: number
  view?: View
  setView(view: View): void
}) {
  const { name } = latest
  const { data, error, refetch } = useQuery({
    // There are others once there is a newer one.
    queryKey: ["skills", agentId, name, latest.version],
    queryFn: ({ signal }) => api.listSkillVersions({ agentId, name }, { signal }),
  })
  const versions = data?.versions ?? []
  const [last, before] = versions
  // Of one that is gone one comes to read what it was.
  const chosen =
    versions.find((v) => v.skill!.version === version) ?? ((latest.deleted && before) || last)
  const is = chosen?.skill ?? latest
  const changed = is.version > 1 && !is.deleted
  const shown = !changed ? "whole" : (view ?? (version === undefined ? "whole" : "changes"))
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
          </Heading>
        }
      >
        {error && !data ? (
          <ReadFailed className="px-4.5 py-3.5" again={refetch} />
        ) : is.deleted ? (
          chosen && (
            <p className="ui px-4.5 py-3.5 text-muted-foreground">{m.skills_deleted_here()}</p>
          )
        ) : (
          <Content agentId={agentId} of={is} changes={chosen?.files ?? []} view={shown} />
        )}
      </Column>
      <Past
        versions={versions}
        of={(v) => v.skill!}
        chosen={is.version}
        to={(v) => ({ to: ".", search: { skill: name, version: v } })}
      >
        {(v) => <Changed of={v} />}
      </Past>
    </>
  )
}

const kinds: Partial<Record<Kind, () => string>> = {
  [Kind.ADDED]: m.skills_file_added,
  [Kind.CHANGED]: m.skills_file_changed,
  [Kind.REMOVED]: m.skills_file_removed,
}

/** Which files a version changed. All of them are new in the first. */
const Changed = ({ of: { skill, files } }: { of: SkillVersion }) =>
  skill!.deleted ? (
    <span className="text-muted-foreground">{m.skills_deleted()}</span>
  ) : (
    <span className="line-clamp-3 wrap-anywhere text-muted-foreground">
      {files.map(({ path, kind }, i) => (
        <span key={path}>
          {i > 0 && m.list_separator()}
          {kind === Kind.REMOVED ? <del className="text-removed">{path}</del> : path}
        </span>
      ))}
    </span>
  )

/** What is in a version. It never changes, so it is read once. */
function Content({
  agentId,
  of: { name, version, description },
  changes,
  view,
}: {
  agentId: string
  of: Skill
  changes: SkillFileChange[]
  view: View
}) {
  const { data, error, refetch } = useQuery({
    queryKey: ["skills", agentId, name, version, "content"],
    queryFn: ({ signal }) => api.getSkillVersion({ agentId, name, version }, { signal }),
    staleTime: Infinity,
  })
  if (!data) return error && <ReadFailed className="px-4.5 py-3.5" again={refetch} />
  const text = body(data.text)
  const marked = view === "changes" ? changes : []
  const removed = marked.filter(({ kind }) => kind === Kind.REMOVED)
  return (
    <>
      {view === "changes" ? (
        <div className="ui px-4.5 py-3.5">
          {marked.some(({ path }) => path === "SKILL.md") ? (
            <div className="max-w-[46em] wrap-anywhere">
              <Compared pieces={data.changes} lines />
            </div>
          ) : (
            <p className="text-muted-foreground">{m.skills_text_same()}</p>
          )}
        </div>
      ) : (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3.5 px-4.5 py-3.5">
          <p className="ui max-w-[46em] text-pretty wrap-anywhere text-muted-foreground">
            {description}
          </p>
          {text && <Article>{text}</Article>}
        </div>
      )}
      {data.truncated && (
        <p className="remark px-4.5 pb-3.5 text-muted-foreground">{m.skills_cut()}</p>
      )}
      <section aria-label={m.skills_files()} className="border-t">
        <h3 className="label px-4.5 pt-3 pb-1.5 text-muted-foreground">{m.skills_files()}</h3>
        {data.files.map((f) => (
          <Saved key={f.path} file={f} change={marked.find(({ path }) => path === f.path)} />
        ))}
        {removed.map(({ path }) => (
          <p key={path} className={cn(lineOf, "justify-start gap-x-3")}>
            <del className="min-w-0 wrap-anywhere text-muted-foreground">{path}</del>
            <span className="label text-removed">{m.skills_file_removed()}</span>
          </p>
        ))}
      </section>
    </>
  )
}

const Saved = ({
  file: { path, size, fileId },
  change,
}: {
  file: SkillFile
  change?: SkillFileChange
}) => (
  <a
    href={address({ id: fileId }, "?download")}
    download
    aria-label={m.files_download({ name: path })}
    className={cn(lineOf, pressable, "flex-nowrap text-foreground! no-underline")}
  >
    <span className="flex min-w-0 flex-wrap items-baseline gap-x-3 wrap-anywhere">
      {path}
      {change && <span className="label text-added">{kinds[change.kind]?.()}</span>}
    </span>
    <span className="flex shrink-0 items-center gap-2.5 text-muted-foreground">
      <span className="label">{sized(Number(size), locale.get())}</span>
      <Download aria-hidden className="size-4" />
    </span>
  </a>
)
