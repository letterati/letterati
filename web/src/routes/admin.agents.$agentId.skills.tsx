import { timestampMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { createFileRoute } from "@tanstack/react-router"
import { cn } from "cn"
import { Download } from "lucide-react"

import { AgentPage } from "@/agent-page"
import { Fold } from "@/fold"
import { transport } from "@/lib/core"
import { address, sized } from "@/lib/files"
import { locale } from "@/lib/look"
import { body } from "@/lib/skill"
import { when } from "@/lib/when"
import { Article } from "@/markdown"
import { Card, lineOf, Part, pressable } from "@/page"
import { m } from "@/paraglide/messages"
import {
  type ListSkillsResponse,
  ListSkillsResponse_Problem as Problem,
  type RefusedSkill,
  RefusedSkill_Reason as Reason,
  type Skill,
  type SkillFile,
  SkillService,
} from "@rpc/letterati/v1/skills_pb"

export const Route = createFileRoute("/admin/agents/$agentId/skills")({ component: One })

const api = createClient(SkillService, transport)

function One() {
  const { agentId } = Route.useParams()
  return (
    <AgentPage id={agentId} about={m.skills_title()}>
      {() => <Kept agentId={agentId} />}
    </AgentPage>
  )
}

/** The ways of doing things that an agent wrote down for itself, to look at and
 * not to change. */
function Kept({ agentId }: { agentId: string }) {
  const { data, error } = useQuery({
    queryKey: ["skills", agentId],
    queryFn: ({ signal }) => api.listSkills({ agentId }, { signal }),
  })
  if (!data) return error && <p className="ui text-stuck">{m.read_failed()}</p>
  return (
    <>
      <Synced of={data} />
      {data.refused.length > 0 && (
        <Part title={m.skills_refused()}>
          <Card>
            {data.refused.map((r) => (
              <div key={r.name} className={cn(lineOf, "flex-nowrap items-start max-sm:flex-col")}>
                <span className="grid min-w-0 gap-0.5 wrap-anywhere">
                  {r.name}
                  <span className="caption text-pretty text-muted-foreground">{why(r, data)}</span>
                </span>
                {r.since && (
                  <span className="label shrink-0 text-muted-foreground">
                    {m.skills_since({ when: when(timestampMs(r.since)) })}
                  </span>
                )}
              </div>
            ))}
          </Card>
        </Part>
      )}
      <Part title={m.skills_title()}>
        {data.skills.length > 0 ? (
          <Card>
            {data.skills.map((s) => (
              <Fold key={s.name} label={s.name} note={s.description} at={s.at}>
                <Content agentId={agentId} of={s} />
                <Fold label={m.all_versions()}>
                  <AllVersions agentId={agentId} latest={s} />
                </Fold>
              </Fold>
            ))}
          </Card>
        ) : (
          <p className="ui text-muted-foreground">{m.skills_none()}</p>
        )}
      </Part>
      {data.gone.length > 0 && (
        <Part title={m.skills_gone()}>
          <Card>
            {data.gone.map((s) => (
              <Fold key={s.name} label={s.name} note={s.description} at={s.at}>
                <AllVersions agentId={agentId} latest={s} />
              </Fold>
            ))}
          </Card>
        </Part>
      )}
    </>
  )
}

/** How the last look at the machine went. A machine that is away is as it should
 * be, and one that is slow may be in time the next time; only what somebody has to
 * put right is told as that. */
function Synced({ of }: { of: ListSkillsResponse }) {
  const stuck = [Problem.STORAGE, Problem.MACHINE, Problem.FAILED].includes(of.problem)
  return (
    <div className="ui grid gap-0.5 text-pretty">
      {of.hasHome ? (
        <>
          {of.problem !== Problem.UNSPECIFIED && (
            <p className={stuck ? "text-stuck" : "text-muted-foreground"}>{problem(of.problem)}</p>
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

function problem(of: Problem) {
  switch (of) {
    case Problem.AWAY:
      return m.skills_away()
    case Problem.LATE:
      return m.skills_late()
    case Problem.STORAGE:
      return m.skills_storage()
    case Problem.MACHINE:
      return m.skills_machine()
    default:
      return m.skills_failed()
  }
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

/** What is in a version. It never changes, so it is read once. */
function Content({ agentId, of: { name, version } }: { agentId: string; of: Skill }) {
  const { data, error } = useQuery({
    queryKey: ["skills", agentId, name, version, "content"],
    queryFn: ({ signal }) => api.getSkillVersion({ agentId, name, version }, { signal }),
    staleTime: Infinity,
  })
  if (!data) return error && <p className="ui px-4.5 py-3.5 text-stuck">{m.read_failed()}</p>
  const text = body(data.text)
  return (
    <>
      {text && (
        <div className="px-4.5 py-3.5">
          <Article>{text}</Article>
        </div>
      )}
      {data.truncated && (
        <p className="caption px-4.5 pb-3.5 text-muted-foreground">{m.skills_cut()}</p>
      )}
      {data.files.length > 0 && (
        <section aria-label={m.skills_files()} className="border-t">
          <h3 className="label px-4.5 pt-3 pb-1.5 text-muted-foreground">{m.skills_files()}</h3>
          {data.files.map((f) => (
            <Saved key={f.path} file={f} />
          ))}
        </section>
      )}
    </>
  )
}

const Saved = ({ file: { path, size, fileId } }: { file: SkillFile }) => (
  <a
    href={address({ id: fileId }, "?download")}
    download
    aria-label={m.files_download({ name: path })}
    className={cn(lineOf, pressable, "flex-nowrap text-foreground! no-underline")}
  >
    <span className="min-w-0 wrap-anywhere">{path}</span>
    <span className="flex shrink-0 items-center gap-2.5 text-muted-foreground">
      <span className="label">{sized(Number(size), locale.get())}</span>
      <Download aria-hidden className="size-4" />
    </span>
  </a>
)

function AllVersions({ agentId, latest: { name, version } }: { agentId: string; latest: Skill }) {
  const { data, error } = useQuery({
    // There are others once there is a newer one.
    queryKey: ["skills", agentId, name, version],
    queryFn: ({ signal }) => api.listSkillVersions({ agentId, name }, { signal }),
  })
  if (error && !data) return <p className="ui px-4.5 py-3.5 text-stuck">{m.read_failed()}</p>
  return (
    <div className="pl-6">
      {data?.versions.map((v) => (
        <Fold
          key={v.version}
          label={m.memory_version({ version: v.version })}
          note={v.deleted ? undefined : v.description}
          at={v.at}
        >
          {v.deleted ? (
            <p className="ui px-4.5 py-3.5 text-muted-foreground">{m.skills_deleted_here()}</p>
          ) : (
            <Content agentId={agentId} of={v} />
          )}
        </Fold>
      ))}
    </div>
  )
}
