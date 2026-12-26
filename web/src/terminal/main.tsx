import "@letterati/fonts-latin/index.css"
import "@fontsource-variable/jetbrains-mono"
import "../index.css"
import "./terminal.css"

import { CSPProvider } from "@base-ui/react/csp-provider"
import { StrictMode } from "react"
import { createRoot } from "react-dom/client"

import { locale, theme } from "@/lib/look"
import { targetOf } from "@/lib/terminal-page"
import { TooltipProvider } from "@/ui/tooltip"

import { Connection } from "./connection"
import { TerminalPage } from "./page"

// Changed in another page, such as the one around this.
window.addEventListener("storage", ({ key, newValue }) => {
  if (key === "letterati.theme") theme.set((newValue ?? "system") as ReturnType<typeof theme.get>)
  if (key === "letterati.locale" && newValue) locale.set(newValue as ReturnType<typeof locale.get>)
})

const target = targetOf(location.href)
if (target) {
  // Loaded anew it is the same visit, and takes nothing over again.
  const [navigation] = performance.getEntriesByType("navigation") as PerformanceNavigationTiming[]
  const connection = new Connection(target, navigation?.type !== "reload")
  const nonce = document.querySelector<HTMLMetaElement>('meta[name="csp-nonce"]')?.content
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <CSPProvider nonce={nonce}>
        <TooltipProvider delay={500}>
          <TerminalPage connection={connection} />
        </TooltipProvider>
      </CSPProvider>
    </StrictMode>,
  )
} else {
  location.replace("/")
}
