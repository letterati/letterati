import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Code, ConnectError } from "@connectrpc/connect"
import { Seal } from "@letterati/react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { type ReactNode, useEffect, useRef, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { Fold } from "@/fold"
import { avatarsOf, kinds, removeYours, restoreAvatar, setAvatar, unfit, you } from "@/lib/avatars"
import type { Person } from "@/lib/mention"
import { portraitOf } from "@/lib/portrait"
import { when } from "@/lib/when"
import { Actions, Why } from "@/models"
import { Card, lineOf } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { Button } from "@/ui/button"

const reasons: Partial<Record<Code, () => string>> = {
  [Code.InvalidArgument]: m.avatar_kind,
  [Code.OutOfRange]: m.avatar_shut,
}

const whyOf = (error: unknown) => (reasons[ConnectError.from(error).code] ?? m.models_failed)()

/** The picture that stands for an agent, to be changed, and those that did before. */
export const AgentAvatar = ({ agent }: { agent: Agent }) => (
  <Card label={m.avatar_title()}>
    <Change whose={agent.id} now={agent} />
    {agent.avatarFileId && (
      <Fold label={m.all_versions()}>
        <Versions agent={agent} />
      </Fold>
    )}
  </Card>
)

/** All of them, and the way back to each. */
function Versions({ agent }: { agent: Agent }) {
  const { data, error, refetch } = useQuery({
    ...avatarsOf(agent.id),
    // There is another one once the agent has it.
    queryKey: [...avatarsOf(agent.id).queryKey, agent.avatarFileId],
  })
  const restore = useMutation({
    mutationFn: (version: number) => restoreAvatar(agent.id, version),
  })
  if (error && !data) return <ReadFailed className="px-4.5 py-3.5" again={refetch} />
  return (
    <>
      {restore.error && (
        <div className="px-4.5 py-3.5">
          <Why reason={{ text: whyOf(restore.error) }} />
        </div>
      )}
      {data?.map(({ version, fileId, bySelf, restoredFrom, at }) => {
        const by = bySelf ? m.avatar_version_self({ version }) : m.avatar_version_you({ version })
        return (
          <div key={version} className={lineOf}>
            <span className="flex min-w-0 items-center gap-3">
              <Seal {...portraitOf({ ...agent, avatarFileId: fileId })} size={40} />
              <span className="grid min-w-0 gap-0.5">
                {by}
                <span className="caption text-muted-foreground">
                  {[
                    ...(at ? [when(timestampMs(at))] : []),
                    ...(restoredFrom ? [m.version_restored({ version: restoredFrom })] : []),
                  ].join(" · ")}
                </span>
              </span>
            </span>
            {fileId !== agent.avatarFileId && (
              <Button
                variant="outline"
                className="max-md:h-11"
                aria-label={`${m.avatar_restore()}: ${by}`}
                disabled={restore.isPending}
                onClick={() => restore.mutate(version)}
              >
                {m.avatar_restore()}
              </Button>
            )}
          </div>
        )
      })}
    </>
  )
}

/** The user's own, which the agents see. */
export function YourAvatar({ name }: { name: string }) {
  const { data } = useQuery(avatarsOf(you))
  const remove = useMutation({ mutationFn: removeYours })
  const fileId = data?.[0]?.fileId
  return (
    <Change whose={you} now={{ name, avatarFileId: fileId }}>
      {fileId && (
        <Button
          variant="outline"
          className="max-md:h-11"
          disabled={remove.isPending}
          onClick={() => remove.mutate()}
        >
          {m.avatar_remove()}
        </Button>
      )}
      {remove.error && <Why reason={{ text: whyOf(remove.error) }} />}
    </Change>
  )
}

/** Shows who somebody is, and once a picture is chosen how they would be. */
function Change({
  whose,
  now,
  children,
}: {
  whose: string
  now: Pick<Person, "name" | "hue" | "avatarFileId">
  /** What else can be done, while no picture is chosen. */
  children?: ReactNode
}) {
  const input = useRef<HTMLInputElement>(null)
  const [next, setNext] = useState<{ picture: File; src: string }>()
  const [unusable, setUnusable] = useState<Code>()
  const save = useMutation({
    mutationFn: (picture: File) => setAvatar(whose, picture),
    onSuccess: () => setNext(undefined),
  })
  const src = next?.src
  useEffect(() => () => void (src && URL.revokeObjectURL(src)), [src])

  function choose(picture?: File) {
    if (!picture) return
    save.reset()
    const why = unfit(picture)
    setUnusable(why)
    setNext(why ? undefined : { picture, src: URL.createObjectURL(picture) })
  }

  return (
    <div className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-4.5 gap-y-3 px-4.5 py-3.5">
      <Seal {...portraitOf(now)} {...(src && { src })} size={64} />
      <div className="grid gap-2">
        <h2 className="ui">{m.avatar_title()}</h2>
        <Actions>
          {next ? (
            <>
              <Button
                className="max-md:h-11"
                disabled={save.isPending}
                onClick={() => save.mutate(next.picture)}
              >
                {m.space_save()}
              </Button>
              <Button
                variant="outline"
                className="max-md:h-11"
                disabled={save.isPending}
                onClick={() => {
                  setNext(undefined)
                  save.reset()
                }}
              >
                {m.forward_leave()}
              </Button>
            </>
          ) : (
            <>
              <Button
                variant="outline"
                className="max-md:h-11"
                onClick={() => input.current?.click()}
              >
                {m.avatar_choose()}
              </Button>
              {children}
            </>
          )}
        </Actions>
        {unusable !== undefined && (
          <Why reason={{ text: (reasons[unusable] ?? m.models_failed)() }} />
        )}
        {save.error && <Why reason={{ text: whyOf(save.error) }} />}
      </div>
      <input
        ref={input}
        type="file"
        hidden
        accept={kinds.join()}
        aria-label={m.avatar_choose()}
        onChange={({ currentTarget: from }) => {
          choose(from.files?.[0])
          // The same one can be chosen again.
          from.value = ""
        }}
      />
    </div>
  )
}
