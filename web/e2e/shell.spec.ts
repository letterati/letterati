import { expect, test } from "@playwright/test"

// A policy that blocks something only says so in the console.
test.beforeEach(({ page }) => {
  page.on("console", (m) => {
    if (m.type() === "error") throw new Error(`console: ${m.text()}`)
  })
  page.on("pageerror", (e) => {
    throw e
  })
})

test("language and appearance change at once and are kept", async ({ page }) => {
  await page.goto("/")
  await page.getByRole("link", { name: "Settings" }).click()
  await page.getByRole("button", { name: "简体中文" }).click()
  await expect(page.getByRole("heading", { name: "设置" })).toBeVisible()
  await page.getByRole("button", { name: "夜间", exact: true }).click()

  await page.reload()
  await expect(page.getByRole("heading", { name: "设置" })).toBeVisible()
  await expect(page.locator("html")).toHaveAttribute("data-theme", "night")
  await expect(page.locator("html")).toHaveAttribute("lang", "zh-Hans")
})

test.describe("in a Chinese browser", () => {
  test.use({ locale: "zh-CN" })
  test("the first visit is in Chinese", async ({ page }) => {
    await page.goto("/settings")
    await expect(page.getByRole("heading", { name: "设置" })).toBeVisible()
  })

  test("Chinese is set in our own typeface", async ({ page }) => {
    await page.goto("/")
    await page.getByRole("textbox", { name: "信", exact: true }).fill("外面在下雨。")
    const loaded = () =>
      page.evaluate(() =>
        [...document.fonts].some(
          // The Latin that belongs to it has no Chinese.
          (f) =>
            /Letterati \w+ SC/.test(f.family) &&
            f.status === "loaded" &&
            !/U\+20-/.test(f.unicodeRange),
        ),
      )
    await expect.poll(loaded).toBe(true)
  })
})

test("on a phone settings have the page, and lead back to the letter", async ({
  page,
  isMobile,
}) => {
  test.skip(!isMobile)
  await page.goto("/settings")
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible()
  await expect(page.getByRole("navigation", { name: "Main" })).toBeHidden()
  await page.getByRole("link", { name: "Back" }).click()
  await expect(page.getByLabel("Its name")).toBeVisible()
})

test("the first letter is kept while it is written", async ({ page }) => {
  await page.goto("/")
  await page.getByLabel("Its name").fill("Ferney")
  const letter = page.getByRole("textbox", { name: "Letter" })
  await letter.fill("It rains.\nCome in.")
  await page.reload()
  await expect(page.getByLabel("Its name")).toHaveValue("Ferney")
  await expect(letter).toHaveValue("It rains.\nCome in.")
})

test("an address that is not there leads home", async ({ page }) => {
  await page.goto("/nowhere")
  await page.getByRole("link", { name: "Go home" }).click()
  await expect(page.getByLabel("Its name")).toBeVisible()
})

test("the settings lead to the administration, and that leads back", async ({ page, isMobile }) => {
  await page.goto("/settings")
  await expect(page.getByText("ChatGPT")).toHaveCount(0)
  await page.getByRole("link", { name: "Administration" }).click()
  const side = page.getByRole("navigation", { name: "Administration" })
  const open = async (name: string) => {
    await side.getByRole("link", { name }).click()
    await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible()
  }
  /** On a phone the list has the page, and so has each page after it. */
  const back = async () => {
    if (!isMobile) return
    await expect(side).toBeHidden()
    await page.getByRole("link", { name: "Back" }).click()
  }
  if (isMobile) await expect(page).toHaveURL("/admin")
  else await expect(page).toHaveURL("/admin/providers")
  // Nobody is there yet, and so there is only what is there for all.
  await expect(side.getByRole("heading")).toHaveText(["Shared"])
  await open("Providers")
  await expect(page.getByRole("group", { name: "ChatGPT" })).toBeVisible()
  await back()
  await open("Models and uses")
  await expect(page.getByRole("link", { name: "Connect a provider first" })).toBeVisible()
  await back()
  await open("Spaces")
  await expect(page.getByText("A Space is a place for your agents")).toBeVisible()
  await back()
  await open("About Letterati")
  await expect(page.getByText("Connected", { exact: true })).toBeVisible()
  await expect(page.getByText("Running since")).toBeVisible()
  await expect(page.getByText("Database migration")).toBeVisible()
  await back()
  await side.getByRole("link", { name: "Back to chat" }).click()
  await expect(page.getByLabel("Its name")).toBeVisible()

  await page.goto("/admin/nothing")
  await expect(page.getByText("Nothing at this address")).toBeVisible()
})
