import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { Check } from "lucide-react"
import { type ReactNode, useEffect, useState } from "react"

import { Command } from "@/command"
import { Elapsed } from "@/elapsed"
import {
  api,
  isMade,
  isNew,
  refusal,
  type Standing,
  standing,
  useAct,
  useSteady,
} from "@/lib/spaces"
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
import { Ask } from "@/space-settings"
import { TerminalLink } from "@/space-terminal"
import { Button, buttonVariants } from "@/ui/button"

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

export const StatePart = (of: { space: Space; agents?: Agent[] }) => (
  <Part title={m.space_state()}>
    <Card>
      <State {...of} />
    </Card>
  </Part>
)

/** How the connection stands, and what the user can do about it. */
export function State({
  space: now,
  agents,
  connecting = false,
}: {
  space: Space
  agents?: Agent[]
  /** There is only what it takes to connect it: how it stands, in a word, is said beside
   * its name, and that it may be left alone is for its own page. */
  connecting?: boolean
}) {
  const space = useSteady(now)
  const { id: spaceId, state, problem, retryAt, connectedAt, ending, container, kibotos } = space
  const how = standing(space)
  const [replacing, setReplacing] = useState(false)
  // What the core made stops with the agent that has it to itself, when the user has
  // not stopped it anyway.
  const alone = space.grants.find((g) => g.mode === GrantMode.EXCLUSIVE)
  const away =
    isMade(space) && space.enabled && state === SpaceState.DISABLED
      ? agents?.find((a) => a.id === alone?.agentId && a.dormantSince)
      : undefined
  const failed = state === SpaceState.FAILED
  const preparing = container?.preparingSince ?? kibotos?.preparingSince
  const gone = failed && problem?.kind === Problem.GONE
  const otherKey =
    gone || (failed && (problem?.kind === Problem.API_KEY || problem?.kind === Problem.PERMISSION))
  const refused = failed && problem?.kind === Problem.KEY_REFUSED
  const steps =
    state === SpaceState.CONFIRM_HOST_KEY ||
    refused ||
    (isNew(space) && (failed || state === SpaceState.CONNECTING))
  const off = space.enabled && !connecting && <Off space={space} />
  // Where there is something else to do, it stands beside that.
  const beside =
    failed ||
    state === SpaceState.TAKEN ||
    state === SpaceState.STOPPED ||
    state === SpaceState.CONNECTED ||
    state === SpaceState.KEY_LOST ||
    (state === SpaceState.DISABLED && !away)
  return (
    <>
      <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-4.5 py-3.5">
        {!connecting && (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <Word of={how} />
            {connectedAt && (
              <span className="label text-muted-foreground">
                {m.space_since({ time: when(timestampMs(connectedAt)) })}
              </span>
            )}
            {kibotos?.alwaysOn && state === SpaceState.CONNECTED && (
              <span className="label text-muted-foreground">{m.space_always_on()}</span>
            )}
            {preparing && (
              <span className="label text-muted-foreground">
                <Elapsed from={timestampMs(preparing)} />
              </span>
            )}
            {failed && retryAt && <Next key={timestampMs(retryAt)} at={timestampMs(retryAt)} />}
          </div>
        )}
        {how.text && (
          <p className="ui text-pretty">
            {away
              ? (away.goodbyeAt ? m.space_rests_parted : m.space_rests_text)({ name: away.name })
              : how.text}
          </p>
        )}
        {failed && problem?.detail && (
          <p className="remark wrap-anywhere text-muted-foreground">{problem.detail}</p>
        )}
        {state === SpaceState.TAKEN && <Command>{forget}</Command>}
        {ending > 0 && (
          <p className="ui text-muted-foreground">{m.space_ending({ count: ending })}</p>
        )}
        {(failed || state === SpaceState.TAKEN) && (
          <Do
            act={() => api.retrySpace({ spaceId })}
            others={
              <>
                {otherKey && (
                  <Link
                    to="/admin/spaces"
                    search={{ change: "kibotos" }}
                    className={cn(buttonVariants({ variant: "outline" }), "max-md:h-11")}
                  >
                    {m.provider_change()}
                  </Link>
                )}
                {gone && !replacing && (
                  <Button
                    variant="outline"
                    className="max-md:h-11"
                    onClick={() => setReplacing(true)}
                  >
                    {m.space_replace()}
                  </Button>
                )}
                {off}
              </>
            }
          >
            {m.space_retry()}
          </Do>
        )}
        {state === SpaceState.STOPPED && (
          <Do
            act={() => api.startSpace({ spaceId })}
            others={
              <>
                <TerminalLink space={space} />
                {off}
              </>
            }
          >
            {m.space_start()}
          </Do>
        )}
        {state === SpaceState.CONNECTED && (
          <Actions>
            <TerminalLink space={space} />
            {off}
          </Actions>
        )}
        {state === SpaceState.KEY_LOST && (
          <Do act={() => api.renewSpaceKey({ spaceId })} others={off}>
            {m.space_key_new()}
          </Do>
        )}
        {state === SpaceState.DISABLED && !away && (
          <Do act={() => api.setSpaceEnabled({ spaceId, enabled: true })}>
            {container ? m.space_start() : kibotos ? m.space_enable() : m.provider_connect()}
          </Do>
        )}
        {!beside && off && <Actions>{off}</Actions>}
        {space.enabled && !connecting && (
          <p className="remark text-pretty text-muted-foreground">
            {container
              ? m.space_stop_text()
              : kibotos
                ? m.space_disable_text()
                : m.space_connection_text()}
          </p>
        )}
      </div>
      {gone && replacing && (
        <Ask
          text={m.space_replace_ask()}
          act={() => api.replaceSpaceMachine({ spaceId }).then(() => setReplacing(false))}
          yes={m.space_replace()}
          no={m.space_leave()}
          close={() => setReplacing(false)}
        />
      )}
      {steps && <Steps space={space} refused={refused} />}
    </>
  )
}

/** Has the core leave the machine alone, until the user says otherwise. */
function Off({ space: { id: spaceId, container, kibotos } }: { space: Space }) {
  const off = useAct(() => api.setSpaceEnabled({ spaceId, enabled: false }))
  return (
    <>
      <Button
        variant="ghost"
        className="max-md:h-11"
        disabled={off.isPending}
        onClick={() => off.mutate()}
      >
        {container ? m.space_stop() : kibotos ? m.space_disable() : m.provider_disconnect()}
      </Button>
      {off.error && (
        <div className="basis-full">
          <Why reason={refusal(off.error)} />
        </div>
      )}
    </>
  )
}

/** The one thing to do about how it stands. */
function Do({
  act,
  others,
  children,
}: {
  act(): Promise<unknown>
  /** What else can be done, beside it. */
  others?: ReactNode
  children: ReactNode
}) {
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
        {others}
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
