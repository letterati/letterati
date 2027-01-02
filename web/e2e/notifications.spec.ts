import { createECDH } from "node:crypto"

import { expect, test } from "@playwright/test"

// The browser is not subscribed with its real push service: what it would be given is made
// up here. The device stays off and is not tested, so that nothing is sent there either.
// Without a window Chromium allows no notifications, whatever it is told, and is gone when a
// service worker sets the number at the icon, so both are only written down.
test("a browser is registered, and shows who wrote", async ({ page, context }) => {
  const key = createECDH("prime256v1")
  key.generateKeys()
  await page.addInitScript((p256dh) => {
    const keys = { p256dh, auth: "AAAAAAAAAAAAAAAAAAAAAA" }
    const made = {
      endpoint: "https://fcm.googleapis.com/fcm/send/made-up",
      expirationTime: null,
      options: { applicationServerKey: null },
      toJSON: () => ({ keys }),
      unsubscribe: () => Promise.resolve(true),
    }
    Object.defineProperty(Notification, "permission", { get: () => "granted" })
    let now: typeof made | null = null
    PushManager.prototype.getSubscription = () => Promise.resolve(now as never)
    PushManager.prototype.subscribe = () => Promise.resolve((now = made) as never)
  }, key.getPublicKey("base64url"))
  await page.goto("/settings")
  const card = page.getByRole("region", { name: "Notifications" })
  await card.getByRole("button", { name: "Register this device" }).click()
  await expect(card.getByText("This device")).toBeVisible()
  await expect(card.getByRole("group", { name: /^Notifications on/ })).toBeVisible()
  await expect(
    card.getByRole("group", { name: /^Notifications on/ }).getByRole("button", { name: "On" }),
  ).toHaveAttribute("aria-pressed", "true")

  // It is given what would come, and what a press on it would open is written down: only a
  // real press may open a window.
  const worker = context.serviceWorkers()[0] ?? (await context.waitForEvent("serviceworker"))
  const done = await worker.evaluate(async () => {
    const here = globalThis as unknown as EventTarget & {
      registration: ServiceWorkerRegistration
      clients: { openWindow(url: string): Promise<null> }
    }
    const shown: { title: string; body?: string; data: unknown }[] = []
    here.registration.showNotification = (title, { body, data } = {}) =>
      Promise.resolve(void shown.push({ title, body, data }))
    const badges: (number | undefined)[] = []
    navigator.setAppBadge = (unread) => Promise.resolve(void badges.push(unread))
    const urls: string[] = []
    here.clients.openWindow = (url) => Promise.resolve(void urls.push(url)).then(() => null)
    const happens = async (kind: string, more: object) => {
      const waits: Promise<unknown>[] = []
      const waitUntil = (until: Promise<unknown>) => waits.push(until)
      here.dispatchEvent(Object.assign(new Event(kind), more, { waitUntil }))
      await Promise.all(waits)
    }
    const told = { agent: "0000", name: "Ferney", event: 1, unread: 1 }
    await happens("push", { data: { json: () => told } })
    await happens("push", { data: { json: () => JSON.parse("no JSON") as unknown } })
    const notification = { close: () => {}, data: shown[0]?.data }
    await happens("notificationclick", { notification })
    return { urls, badges, shown: shown.map(({ title, body }) => `${title}: ${body}`) }
  })
  expect(done).toEqual({
    urls: ["/agents/0000"],
    badges: [1],
    shown: ["Ferney: New message", "Letterati: New message"],
  })

  await card.getByRole("button", { name: /^More actions/ }).click()
  await page.getByRole("menuitem", { name: "Delete" }).click()
  await card.getByRole("button", { name: "Delete", exact: true }).click()
  await expect(card.getByText("No devices registered")).toBeVisible()
})

// The same service worker keeps the shell of the page.
test("a page opens while the core does not answer, and goes on once it does", async ({
  page,
  context,
}) => {
  await page.goto("/settings")
  // It is active only once it has kept all.
  await page.evaluate(() => navigator.serviceWorker.ready.then(() => {}))
  await context.setOffline(true)
  await page.goto("/admin/status")
  await expect(page.getByRole("heading", { name: "Can’t reach Letterati" })).toBeVisible()
  await context.setOffline(false)
  await expect(page.getByRole("heading", { name: "Status", level: 1 })).toBeVisible()
})
