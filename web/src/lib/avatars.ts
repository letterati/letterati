import { fromJson, type JsonValue } from "@bufbuild/protobuf"
import { Code, ConnectError, createClient } from "@connectrpc/connect"

import { AvatarService } from "@rpc/letterati/v1/avatars_pb"
import { FileSchema } from "@rpc/letterati/v1/conversations_pb"

import { known } from "./agents"
import { transport } from "./core"
import { queries } from "./models"

const api = createClient(AvatarService, transport)

/** The kinds the core makes an avatar of, and how big it lets a file be. */
export const kinds = ["image/png", "image/jpeg", "image/webp"]
const biggest = 20 << 20

/** What `whose` is for the user themselves. */
export const you = ""

const key = (whose: string) => ["avatars", whose]

/** All that somebody has had, the newest first. */
export const avatarsOf = (whose: string) => ({
  queryKey: key(whose),
  queryFn: async ({ signal }: { signal: AbortSignal }) =>
    (await api.listAvatars({ agentId: whose }, { signal })).avatars,
})

/** Does something about an avatar. What a page shows of an agent comes by itself. */
async function change(whose: string, act: () => Promise<unknown>) {
  await (whose === you ? act() : known(act))
  await queries.invalidateQueries({ queryKey: key(whose) })
}

/** What is wrong with a picture that needs not be sent for that. */
export function unfit({ type, size }: File): Code | undefined {
  if (!kinds.includes(type)) return Code.InvalidArgument
  return size > biggest ? Code.OutOfRange : undefined
}

export async function setAvatar(whose: string, picture: File) {
  const fileId = await send(picture)
  await change(whose, () => api.setAvatar({ agentId: whose, fileId }))
}

export const restoreAvatar = (whose: string, version: number) =>
  change(whose, () => api.restoreAvatar({ agentId: whose, version }))

export const removeYours = () => change(you, () => api.removeAvatar({}))

async function send(picture: File) {
  const answer = await fetch(`/files/?name=${encodeURIComponent(picture.name)}`, {
    method: "POST",
    headers: { "Content-Type": "application/octet-stream" },
    body: picture,
  })
  const said = (await answer.json()) as JsonValue
  if (!answer.ok) {
    const { code } = said as { code?: string }
    throw new ConnectError(
      "the picture was not taken",
      // The core may take smaller files than an avatar can be.
      code === "resource_exhausted" ? Code.OutOfRange : Code.Unavailable,
    )
  }
  return fromJson(FileSchema, said, { ignoreUnknownFields: true }).id
}
