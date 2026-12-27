import { execFileSync } from "node:child_process"
import path from "node:path"

import { paraglideVitePlugin } from "@inlang/paraglide-js"
import tailwindcss from "@tailwindcss/vite"
import { tanstackRouter } from "@tanstack/router-plugin/vite"
import react from "@vitejs/plugin-react"
import { loadEnv, type Plugin } from "vite"
import { defineConfig } from "vitest/config"

import { emojiData } from "./emoji-data.ts"

// The core `mise run dev` starts with deploy/letterati.dev.toml.
const core = process.env.LETTERATI_CORE_URL ?? "http://127.0.0.1:7881"
const { LETTERATI_DEV_HOST } = loadEnv(
  "development",
  path.resolve(import.meta.dirname, "../.dev"),
  "LETTERATI_DEV_HOST",
)

/** Writes the design tokens' CSS and types before anything reads them, and again
 * whenever what they are made from changes. */
function designTokens(): Plugin {
  const dir = path.resolve(import.meta.dirname, "packages/tokens")
  const dist = path.join(dir, "dist")
  const build = () =>
    execFileSync(process.execPath, [path.join(dir, "build.mjs")], { stdio: "inherit" })
  return {
    name: "letterati:tokens",
    buildStart: () => void build(),
    configureServer({ watcher, config }) {
      watcher.on("change", (file) => {
        if (!file.startsWith(dir + path.sep) || file.startsWith(dist)) return
        try {
          build()
        } catch {
          // It has said what is wrong; the last good ones stay until it is right.
          config.logger.error("The design tokens were not written anew.")
        }
      })
    },
  }
}

/** The core serves terminal.html for all that is under /terminal/ (internal/server), and so
 * does the dev server. */
const terminalPage: Plugin = {
  name: "letterati:terminal",
  configureServer({ middlewares }) {
    middlewares.use((req, _res, next) => {
      if (req.url?.startsWith("/terminal/")) req.url = "/terminal.html"
      next()
    })
  },
}

export default defineConfig({
  plugins: [
    designTokens(),
    terminalPage,
    emojiData(),
    paraglideVitePlugin({ project: "./project.inlang", outdir: "./src/paraglide" }),
    tanstackRouter({ target: "react", autoCodeSplitting: true }),
    react(),
    tailwindcss(),
  ],
  resolve: {
    alias: {
      "@": path.resolve(import.meta.dirname, "src"),
      "@rpc": path.resolve(import.meta.dirname, "rpc"),
    },
  },
  build: {
    // The licences of the packages that are in the pages ask to go along with them.
    license: { fileName: "licenses.md" },
    // The core's policy allows fonts from itself only, not inside the CSS.
    assetsInlineLimit: (file) => (file.endsWith(".woff2") ? false : undefined),
    rolldownOptions: { input: ["index.html", "terminal.html"] },
  },
  // One that loads each language by itself is made of several files.
  worker: { format: "es" },
  server: {
    // Where localhost resolves to ::1 first, Vite would listen there only,
    // and a port forwarded over IPv4 would find nothing.
    host: "127.0.0.1",
    port: 7882,
    allowedHosts: LETTERATI_DEV_HOST ? [LETTERATI_DEV_HOST] : [],
    strictPort: true,
    // Only calls: the generated code under rpc/ is served at /rpc/ too.
    proxy: {
      "^/rpc/[^/]+Service/": { target: core },
      "/files/": { target: core },
      "^/run$": { target: core },
    },
  },
  test: { include: ["src/**/*.test.{ts,tsx}", "packages/*/test/**/*.test.{ts,tsx}"] },
})
