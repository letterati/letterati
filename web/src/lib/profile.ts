import { createClient } from "@connectrpc/connect"

import { type Profile, ProfileService } from "@rpc/letterati/v1/profile_pb"

import { known } from "./agents"
import { listen, transport } from "./core"
import { store } from "./store"

const api = createClient(ProfileService, transport)

/** What the user says of themselves. Not known until the core has answered. */
const profile = store<Profile | undefined>(undefined)
export const useProfile = profile.use
listen(({ profile: next }) => next && profile.set(next))

/** Changes what is given and leaves the rest. */
export const changeProfile = (to: Parameters<typeof api.changeProfile>[0]) =>
  known(() => api.changeProfile(to))
