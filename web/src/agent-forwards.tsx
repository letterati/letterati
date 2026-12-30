import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Ellipsis } from "lucide-react"
import { useId, useState } from "react"

import { api, target, trouble, useForwards } from "@/lib/forwards"
import { useAct } from "@/lib/spaces"
import { when } from "@/lib/when"
import { Actions, Why } from "@/models"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Forward } from "@rpc/letterati/v1/forwards_pb"
import { Button } from "@/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"

/** The links by which the user opens what an agent has in one of its Spaces. */
export function Forwards({ spaceId, agent }: { spaceId: string; agent: Agent }) {
  const id = useId()
  const { data, error } = useForwards(agent.id)
  if (error && !data) return <p className="ui text-stuck">{m.forwards_failed()}</p>
  const here = data?.forwards.filter((f) => f.spaceId === spaceId)
  if (!here?.length) return null
  return (
    <section aria-labelledby={id} className="grid grid-cols-[minmax(0,1fr)] gap-1">
      <h3 id={id} className="caption text-muted-foreground">
        {m.forwards_title()}
      </h3>
      {!data!.ready && <p className="ui text-pretty text-caution">{m.forwards_not_ready()}</p>}
      <ul className="-mx-2 border-t">
        {here.map((f) => (
          <One key={f.id} forward={f} agent={agent} />
        ))}
      </ul>
    </section>
  )
}

function One({ forward, agent }: { forward: Forward; agent: Agent }) {
  const [asking, ask] = useState<"public" | "close">()
  const { id: forwardId, name, url, createdAt } = forward
  const hide = useAct(() => api.setForwardPublic({ forwardId, public: false }))
  const wrong = trouble(forward)
  return (
    <li className="grid grid-cols-[minmax(0,1fr)] gap-3 border-b px-2 py-1.5" aria-label={name}>
      <div className="flex items-center gap-2">
        <div className="relative min-w-0 flex-1">
          <div className="flex min-w-0 items-baseline gap-2.5">
            {url ? (
              // On a phone all that is written here opens it: the name alone is too low.
              <a
                href={url}
                target="_blank"
                rel="noreferrer"
                className="ui truncate text-primary underline underline-offset-3 outline-none focus-visible:ring-2 focus-visible:ring-ring max-md:py-1.5 max-md:after:absolute max-md:after:inset-0"
              >
                {name}
              </a>
            ) : (
              <span className="ui truncate">{name}</span>
            )}
            {forward.public && (
              <span className="label shrink-0 text-caution">{m.forward_public()}</span>
            )}
            {wrong && <span className="label shrink-0 text-fault">{wrong}</span>}
          </div>
          <div className="caption flex min-w-0 gap-x-3 text-muted-foreground">
            <span className="truncate" title={target(forward)}>
              {target(forward)}
            </span>
            {createdAt && <span className="shrink-0">{when(timestampMs(createdAt))}</span>}
          </div>
        </div>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={<Button variant="ghost" size="icon" className="max-md:size-11" />}
            aria-label={m.forward_more({ name })}
          >
            <Ellipsis />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-auto min-w-36">
            {/* Over plain HTTP a browser has no clipboard for a page. */}
            {url && !!navigator.clipboard && (
              <DropdownMenuItem onClick={() => void navigator.clipboard.writeText(url)}>
                {m.forward_copy()}
              </DropdownMenuItem>
            )}
            {forward.public ? (
              <DropdownMenuItem onClick={() => hide.mutate()}>{m.forward_hide()}</DropdownMenuItem>
            ) : (
              <DropdownMenuItem onClick={() => ask("public")}>{m.forward_show()}</DropdownMenuItem>
            )}
            <DropdownMenuItem variant="destructive" onClick={() => ask("close")}>
              {m.forward_close()}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      {hide.error && <Why reason={{ text: m.models_failed() }} />}
      {asking === "public" && !forward.public && (
        <Sure
          text={(forward.to.case === "port" ? m.forward_show_port : m.forward_show_path)({ name })}
          act={() => api.setForwardPublic({ forwardId, public: true })}
          yes={m.forward_show_yes()}
          close={() => ask(undefined)}
        />
      )}
      {asking === "close" && (
        <Sure
          text={m.forward_close_text({ name, agent: agent.name })}
          act={() => api.closeForward({ forwardId })}
          yes={m.forward_close()}
          close={() => ask(undefined)}
        />
      )}
    </li>
  )
}

function Sure({
  text,
  act,
  yes,
  close,
}: {
  text: string
  act(): Promise<unknown>
  yes: string
  close(): void
}) {
  const doing = useAct(act)
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3 pb-1.5">
      <p className="ui text-pretty wrap-anywhere">{text}</p>
      {doing.error && <Why reason={{ text: m.models_failed() }} />}
      <Actions>
        <Button
          variant="destructive"
          className="max-md:h-11"
          disabled={doing.isPending}
          onClick={() => doing.mutate(undefined, { onSuccess: close })}
        >
          {yes}
        </Button>
        <Button variant="ghost" className="max-md:h-11" disabled={doing.isPending} onClick={close}>
          {m.forward_leave()}
        </Button>
      </Actions>
    </div>
  )
}
