import { timestampMs } from "@bufbuild/protobuf/wkt"
import { cn } from "cn"
import { Check } from "lucide-react"
import { type ReactNode, useEffect, useState } from "react"

import { Command } from "@/command"
import { Elapsed } from "@/elapsed"
import { api, isNew, refusal, type Standing, standing, useAct, useSteady } from "@/lib/spaces"
import { when } from "@/lib/when"
import { Actions, Why } from "@/models"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  ConnectionProblem_Kind as Problem,
  GrantMode,
  type Space,
  SpaceState,
} from "@rpc/letterati/v1/spaces_pb"
import { Button } from "@/ui/button"

const tones: Record<Standing["tone"], string> = {
  done: "text-done",
  working: "text-working",
  waiting: "bg-waiting px-1.5 py-0.5 text-on-waiting",
  stuck: "text-stuck",
  fault: "text-fault",
  plain: "text-muted-foreground",
}

/** How a Space stands, in a word. */
export const Word = ({ of: { word, tone } }: { of: Standing }) => (
  <span className={cn("label", tones[tone])}>{word}</span>
)

const registration = "~/.letterati/registration"
export const forget = `rm ${registration}`

/** How the connection stands, and what the user can do about it. */
export function StatePart({ space: now, agents }: { space: Space; agents?: Agent[] }) {
  const space = useSteady(now)
  const { id: spaceId, state, problem, retryAt, connectedAt, ending, container } = space
  const how = standing(space)
  // A container stops with the agent that has it to itself, when the user has not
  // stopped it anyway.
  const alone = space.grants.find((g) => g.mode === GrantMode.EXCLUSIVE)
  const away =
    container && space.enabled && state === SpaceState.DISABLED
      ? agents?.find((a) => a.id === alone?.agentId && a.dormantSince)
      : undefined
  const failed = state === SpaceState.FAILED
  const refused = failed && problem?.kind === Problem.KEY_REFUSED
  const steps =
    state === SpaceState.CONFIRM_HOST_KEY ||
    refused ||
    (isNew(space) && (failed || state === SpaceState.CONNECTING))
  return (
    <Part title={m.space_state()}>
      <Card>
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-4.5 py-3.5">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <Word of={how} />
            {connectedAt && (
              <span className="label text-muted-foreground">
                {m.space_since({ time: when(timestampMs(connectedAt)) })}
              </span>
            )}
            {container?.preparingSince && (
              <span className="label text-muted-foreground">
                <Elapsed from={timestampMs(container.preparingSince)} />
              </span>
            )}
            {failed && retryAt && <Next key={timestampMs(retryAt)} at={timestampMs(retryAt)} />}
          </div>
          {how.text && (
            <p className="ui text-pretty">
              {away
                ? (away.goodbyeAt ? m.space_rests_parted : m.space_rests_text)({ name: away.name })
                : how.text}
            </p>
          )}
          {failed && problem?.detail && (
            <p className="caption wrap-anywhere text-muted-foreground">{problem.detail}</p>
          )}
          {state === SpaceState.TAKEN && <Command>{forget}</Command>}
          {ending > 0 && (
            <p className="ui text-muted-foreground">{m.space_ending({ count: ending })}</p>
          )}
          {(failed || state === SpaceState.TAKEN) && (
            <Do act={() => api.retrySpace({ spaceId })}>{m.space_retry()}</Do>
          )}
          {state === SpaceState.KEY_LOST && (
            <Do act={() => api.renewSpaceKey({ spaceId })}>{m.space_key_new()}</Do>
          )}
          {state === SpaceState.DISABLED && !away && (
            <Do act={() => api.setSpaceEnabled({ spaceId, enabled: true })}>
              {container ? m.space_start() : m.provider_connect()}
            </Do>
          )}
        </div>
        {steps && <Steps space={space} refused={refused} />}
      </Card>
    </Part>
  )
}

/** The one thing to do about how it stands. */
function Do({ act, children }: { act(): Promise<unknown>; children: ReactNode }) {
  const doing = useAct(act)
  return (
    <>
      {doing.error && <Why reason={refusal(doing.error)} />}
      <Actions>
        <Button
          variant="outline"
          className="max-md:h-11"
          disabled={doing.isPending}
          onClick={() => doing.mutate()}
        >
          {children}
        </Button>
      </Actions>
    </>
  )
}

const left = (at: number) => Math.max(0, Math.ceil((at - Date.now()) / 1000))

/** Counts down to the next try. */
function Next({ at }: { at: number }) {
  const [seconds, setSeconds] = useState(() => left(at))
  useEffect(() => {
    const timer = setInterval(() => setSeconds(left(at)), 1000)
    return () => clearInterval(timer)
  }, [at])
  return (
    <span className="label text-muted-foreground tabular-nums">
      {seconds > 0 ? m.space_next({ seconds }) : m.space_next_now()}
    </span>
  )
}

/** What it takes to connect a machine. The core cannot know whether its key
 * is there, so that step is never done; and a host shows its fingerprint
 * before it looks at a key, so the second may come up first. */
function Steps({ space, refused }: { space: Space; refused: boolean }) {
  const { place, publicKey, hostKeyFingerprint: fingerprint } = space
  const confirming = space.state === SpaceState.CONFIRM_HOST_KEY
  const known = !confirming && !!fingerprint
  return (
    <ol className="border-t">
      <Step n={1} title={m.space_step_key()} mark={refused ? "border-stuck text-stuck" : ""}>
        <p className="ui text-muted-foreground">
          {m.space_step_key_how({ user: place?.user ?? "" })}
        </p>
        <Command>
          {`mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo '${publicKey}' >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys`}
        </Command>
      </Step>
      <Step
        n={known ? <Check className="size-3.5" /> : 2}
        title={m.space_step_host()}
        mark={confirming ? "border-waiting text-waiting" : known ? "border-done text-done" : ""}
      >
        {confirming ? (
          <Confirm space={space} />
        ) : known ? (
          <p className="code wrap-anywhere text-muted-foreground">{fingerprint}</p>
        ) : (
          <p className="ui text-muted-foreground">{m.space_step_host_later()}</p>
        )}
      </Step>
      <Step n={3} title={m.space_step_connect()}>
        <p className="ui text-muted-foreground">{m.space_step_connect_how()}</p>
      </Step>
    </ol>
  )
}

/** One of the things to do in turn. */
export const Step = ({
  n,
  title,
  mark,
  children,
}: {
  n: ReactNode
  title: string
  /** The colour of its number. */
  mark?: string
  children: ReactNode
}) => (
  <li className="flex gap-3 border-t px-4.5 py-3.5 first:border-t-0">
    <span
      className={cn(
        "caption grid size-5 shrink-0 place-items-center rounded-full border border-input text-muted-foreground",
        mark,
      )}
    >
      {n}
    </span>
    <div className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)] gap-2">
      <h3 className="ui-strong">{title}</h3>
      {children}
    </div>
  </li>
)

/** Read from sshd's own files, since it may listen on any port. */
const fingerprints = "for f in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf $f; done"

function Confirm({
  space: { id: spaceId, hostKeyFingerprint: fingerprint, hostKeyChanged: changed },
}: {
  space: Space
}) {
  const confirm = useAct(() => api.confirmHostKey({ spaceId, fingerprint }))
  return (
    <>
      <p className="code text-[17px]! leading-7! wrap-anywhere">{fingerprint}</p>
      <p className="ui text-pretty text-muted-foreground">{m.space_step_host_how()}</p>
      <Command>{fingerprints}</Command>
      {confirm.error && <Why reason={refusal(confirm.error)} />}
      <Actions>
        <Button
          variant={changed ? "destructive" : "default"}
          className="max-md:h-11"
          disabled={confirm.isPending}
          onClick={() => confirm.mutate()}
        >
          {changed ? m.space_step_host_changed() : m.space_step_host_yes()}
        </Button>
      </Actions>
    </>
  )
}
