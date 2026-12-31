import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { useMutation, useQuery } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import {
  Access,
  type Contact,
  type ContactRules,
  ContactService,
} from "@rpc/letterati/v1/contacts_pb"

import { transport } from "./core"
import { called, platformName } from "./im"
import { refreshing } from "./refresh"

const api = createClient(ContactService, transport)

const queryKey = ["contacts"]
const listKey = (agentId: string) => [...queryKey, "of", agentId]
const oneKey = (id: string) => [...queryKey, id]
const refresh = refreshing(queryKey)

/** The people besides the user who write to an agent, the latest first, and who of
 * them may. */
export const useContacts = (agentId: string, enabled = true) =>
  useQuery({
    queryKey: listKey(agentId),
    queryFn: ({ signal }) => api.listContacts({ agentId }, { signal }),
    enabled,
  })

/** One of them. Nothing until that is known, and null when there is none. */
export function useContact(id: string): {
  contact?: Contact | null
  failed: boolean
  again(): unknown
} {
  const {
    data,
    error,
    refetch: again,
  } = useQuery({
    queryKey: oneKey(id),
    queryFn: ({ signal }) => api.getContact({ id }, { signal }),
  })
  const code = error && ConnectError.from(error).code
  if (code === Code.NotFound || code === Code.InvalidArgument)
    return { contact: null, failed: false, again }
  return { contact: data?.contact, failed: !!error && !data, again }
}

export const useAccess = (id: string) =>
  useMutation({
    mutationFn: (access: Access) => api.setAccess({ id, access }),
    onSettled: refresh,
  })

export const useRules = (agentId: string) =>
  useMutation({
    mutationFn: (rules: Pick<ContactRules, "open" | "wakes">) =>
      api.setContactRules({ agentId, rules }),
    onSettled: refresh,
  })

/** Why somebody may not talk with the agent, in a word. */
export const refusedText = ({ access }: Pick<Contact, "access">) =>
  access === Access.BLOCKED ? m.contact_blocked() : m.contact_refused_default()

/** What an account is called, so that it is not taken for another. */
export const accountOf = (contact: Contact) =>
  `${called(contact)} · ${platformName(contact.platform)}`
