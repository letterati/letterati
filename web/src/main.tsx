import "@letterati/fonts-latin/index.css"
import "@fontsource-variable/jetbrains-mono"
import "./index.css"

import { CSPProvider } from "@base-ui/react/csp-provider"
import { QueryClientProvider } from "@tanstack/react-query"
import { createRouter, RouterProvider } from "@tanstack/react-router"
import { StrictMode, useEffect } from "react"
import { createRoot } from "react-dom/client"

import { locale } from "@/lib/look"
import { queries } from "@/lib/models"
import { watchNotifications } from "@/lib/notifications"
import { moved, watchPresence } from "@/lib/presence"
import { registerWorker } from "@/lib/worker"
import { TooltipProvider } from "@/ui/tooltip"

import { routeTree } from "./routeTree.gen"

watchPresence()
watchNotifications()

const router = createRouter({ routeTree })
router.subscribe("onResolved", moved)

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router
  }
}

// The core's policy applies a <style> only with the page's nonce.
const nonce = document.querySelector<HTMLMetaElement>('meta[name="csp-nonce"]')?.content

/** Messages are plain function calls, so another language draws the page anew. */
function App() {
  const language = locale.use()
  useEffect(() => {
    // The dev server would build it anew for each page, and has it keep nothing.
    if (import.meta.env.PROD && "serviceWorker" in navigator)
      registerWorker(language).catch(() => {})
  }, [language])
  return <RouterProvider key={language} router={router} />
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <CSPProvider nonce={nonce}>
      <QueryClientProvider client={queries}>
        <TooltipProvider delay={500}>
          <App />
        </TooltipProvider>
      </QueryClientProvider>
    </CSPProvider>
  </StrictMode>,
)

// Chinese comes in some hundred slices, and a browser fetches those with the
// characters on the page. The list of them alone is half a megabyte, so it
// waits until the page is there. Any language of the page may show Chinese.
void import("@letterati/fonts-sc/index.css")
