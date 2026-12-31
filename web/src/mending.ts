import { isCompatible } from "@/lib/models"
import { m } from "@/paraglide/messages"
import { ModelProblem_Kind as Kind } from "@rpc/letterati/v1/models_pb"

/** Where what is wrong with a provider is put right, and what is done there. Where that is
 * to connect it anew, the page opens the form for it. */
export function mending(provider: string, kind: Kind) {
  const connects = kind === Kind.NOT_CONNECTED || kind === Kind.AUTH
  return {
    to: "/admin/providers",
    search: connects && provider ? { change: provider } : {},
    label: !connects
      ? m.timeline_show()
      : kind === Kind.NOT_CONNECTED
        ? m.status_connect()
        : provider === "chatgpt"
          ? m.provider_login_again()
          : isCompatible(provider)
            ? m.compatible_change()
            : m.provider_change(),
  } as const
}
