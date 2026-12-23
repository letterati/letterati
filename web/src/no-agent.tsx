import { m } from "@/paraglide/messages"
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/ui/empty"

export function NoAgent() {
  return (
    <Empty className="h-full">
      <EmptyHeader>
        <EmptyTitle className="ui-strong">{m.empty_title()}</EmptyTitle>
        <EmptyDescription>{m.empty_note()}</EmptyDescription>
      </EmptyHeader>
    </Empty>
  )
}
