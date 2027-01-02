import { timestampFromMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { useEffect, useState } from "react"

import type { Kept } from "@/sw"
import {
  type NotificationDevice,
  NotificationService,
  PushResult,
} from "@rpc/letterati/v1/notifications_pb"

import { isParted } from "./agents"
import { browser, isInstalled, isIOS } from "./browser"
import { listen, transport } from "./core"
import { locale } from "./look"
import { queries } from "./models"
import { keep, recall } from "./preference"
import { registerWorker } from "./worker"

export const api = createClient(NotificationService, transport)

const queryKey = ["notifications"]
const queryFn = ({ signal }: { signal: AbortSignal }) => api.getNotifications({}, { signal })
export const useNotifications = () => useQuery({ queryKey, queryFn })
export const refresh = () => queries.invalidateQueries({ queryKey })

/** Which of the devices this browser is. */
const deviceKey = "letterati.notification-device"
export const localDevice = () => recall(deviceKey) ?? undefined

/** Why nothing can be shown in this browser, or that it can. */
export function hindrance() {
  if (isIOS && !isInstalled) return "home-screen"
  if (!("serviceWorker" in navigator && "PushManager" in window && "Notification" in window))
    return "unsupported"
  return Notification.permission === "denied" ? "denied" : undefined
}

const bytes = (key: string) =>
  Uint8Array.from(atob(key.replaceAll("-", "+").replaceAll("_", "/")), (c) => c.codePointAt(0)!)

/** Whether nothing sent to a subscription arrives any more. */
function isObsolete({ options, expirationTime }: PushSubscription, key: Uint8Array) {
  const made = options.applicationServerKey && new Uint8Array(options.applicationServerKey)
  return (
    (made && key.some((byte, i) => byte !== made[i])) ||
    (expirationTime !== null && expirationTime <= Date.now())
  )
}

interface Ready {
  registration?: ServiceWorkerRegistration
  /** How the device was when this was found out. */
  revision?: bigint
  subscribed: boolean
  failed?: boolean
}

/** Has everything ready before the user presses anything: a browser asks them only right
 * after that. The service worker speaks the language of the pages. */
export function useReady(publicKey: string | undefined, device: NotificationDevice | undefined) {
  const [ready, setReady] = useState<Ready>()
  const language = locale.use()
  const gone = device?.lastResult === PushResult.GONE
  const revision = device?.revision
  useEffect(() => {
    if (!publicKey || hindrance()) return
    let ignore = false
    async function prepare() {
      await registerWorker(language)
      const registration = await navigator.serviceWorker.ready
      const was = await registration.pushManager.getSubscription()
      const lost = was && (gone || isObsolete(was, bytes(publicKey!)))
      if (lost) await was.unsubscribe()
      return { registration, subscribed: !!was && !lost }
    }
    prepare()
      .catch(() => ({ subscribed: false, failed: true }))
      .then((now) => ignore || setReady({ ...now, revision }))
    return () => {
      ignore = true
    }
  }, [publicKey, language, gone, revision])
  return ready?.revision === revision ? ready : undefined
}

/** Registers this browser, for the first time or anew. To be called while the user presses
 * something. */
export function register(
  { pushManager }: ServiceWorkerRegistration,
  publicKey: string,
  device: NotificationDevice | undefined,
) {
  const subscribing = pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey: bytes(publicKey),
  })
  return async () => {
    const subscription = await subscribing
    const { endpoint, expirationTime } = subscription
    const { keys } = subscription.toJSON()
    const { id } = await api.subscribeDevice({
      id: device?.id,
      revision: device?.revision,
      name: browser(),
      platform: browser(),
      publicKey,
      endpoint,
      p256dh: keys?.p256dh,
      auth: keys?.auth,
      expiresAt: expirationTime === null ? undefined : timestampFromMs(expirationTime),
    })
    keep(deviceKey, id)
    return undefined
  }
}

const registered = () => navigator.serviceWorker?.getRegistration("/")

/** Has this browser no longer take anything, once it is none of the devices. */
export async function forget() {
  const registration = await registered()
  const subscription = await registration?.pushManager.getSubscription()
  await subscription?.unsubscribe()
  keep(deviceKey, undefined)
}

/** Up to which event the core has told how things are, and which agents have nothing
 * unread by then. */
let known = 0n
let read: ReadonlySet<string> = new Set()

/** Takes away the notifications of what has been read, here or on another device. */
async function tidy() {
  if (!localDevice()) return
  const shown = (await (await registered())?.getNotifications()) ?? []
  for (const one of shown) {
    const { agent, event } = (one.data ?? {}) as Kept
    if (agent && event && BigInt(event) <= known && read.has(agent)) one.close()
  }
}

/** Keeps the notifications of this browser and the number at its icon as things are, for as
 * long as the page is open. */
export function watchNotifications() {
  let badge: number | undefined
  let checked = false
  listen(({ agents, lastEvent }) => {
    known = lastEvent
    read = new Set(agents.filter((a) => a.unread === 0).map((a) => a.id))
    tidy().catch(() => {})
    const unread = agents.reduce((sum, a) => sum + (isParted(a) ? 0 : a.unread), 0)
    if (unread !== badge) {
      badge = unread
      const shown = unread ? navigator.setAppBadge?.(unread) : navigator.clearAppBadge?.()
      // Not every system has one.
      shown?.catch(() => {})
    }
    if (checked) return
    checked = true
    const device = localDevice()
    if (!device) return
    // It may have been deleted on another one.
    api
      .getNotifications({})
      .then(({ devices }) => (devices.some((d) => d.id === device) ? undefined : forget()))
      .catch(() => {})
  })
  navigator.serviceWorker?.addEventListener("message", () => void tidy().catch(() => {}))
}
