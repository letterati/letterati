import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { useMutation, useQuery } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import {
  Access,
  type Contact,
  type ContactRules,
  ContactService,
  type GetContactResponse,
} from "@rpc/letterati/v1/contacts_pb"

import { listen, transport } from "./core"
import { called, platformName } from "./im"
import { queries } from "./models"

const api = createClient(ContactService, transport)

const queryKey = ["contacts"]
const listKey = (agentId: string) => [...queryKey, "of", agentId]
const oneKey = (id: string) => [...queryKey, id]
const refresh = () => queries.invalidateQueries({ queryKey })

/** The people besides the user who write to an agent, the latest first, and who of
 * them may. */
export const useContacts = (agentId: string, enabled = true) =>
  useQuery({
    queryKey: listKey(agentId),
    queryFn: ({ signal }) => api.listContacts({ agentId }, { signal }),
    enabled,
  })

/** One of them. Nothing until that is known, and null when there is none. */
export function useContact(id: string): { contact?: Contact | null; failed: boolean } {
  const { data, error } = useQuery({
    queryKey: oneKey(id),
    queryFn: ({ signal }) => api.getContact({ id }, { signal }),
  })
  const code = error && ConnectError.from(error).code
  if (code === Code.NotFound || code === Code.InvalidArgument)
    return { contact: null, failed: false }
  return { contact: data?.contact, failed: !!error && !data }
}

/** The core answers whenever anything is not as it was, sometimes many times in a
 * second. Only a page that shows some of this asks again. */
let soon: ReturnType<typeof setTimeout> | undefined
listen(() => {
  soon ??= setTimeout(() => {
    soon = undefined
    void refresh()
  }, 100)
})

/** Shows what was said there as read before the core has said so. */
export const showContactRead = (id: string) =>
  queries.setQueryData<GetContactResponse>(oneKey(id), (now) =>
    now?.contact ? { ...now, contact: { ...now.contact, unread: 0 } } : now,
  )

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

/** Whether somebody may talk with the agent, and who decided that, in a word. */
export function accessText({ access, open }: Pick<Contact, "access" | "open">) {
  if (access === Access.BLOCKED) return m.contact_blocked()
  if (access === Access.ALLOWED) return m.contact_allowed()
  return open ? m.contact_allowed_default() : m.contact_refused_default()
}

/** What an account is called, so that it is not taken for another. */
export const accountOf = (contact: Contact) =>
  `${called(contact)} · ${platformName(contact.platform)}`
