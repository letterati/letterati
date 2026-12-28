import { execFileSync } from "node:child_process"
import path from "node:path"

import { compile, paraglideVitePlugin } from "@inlang/paraglide-js"
import tailwindcss from "@tailwindcss/vite"
import { tanstackRouter } from "@tanstack/router-plugin/vite"
import react from "@vitejs/plugin-react"
import { build as bundle, loadEnv, type Plugin } from "vite"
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

const alias = {
  "@": path.resolve(import.meta.dirname, "src"),
  "@rpc": path.resolve(import.meta.dirname, "rpc"),
}

/** Makes /sw.js of src/sw.ts. A browser finds a service worker at one address for good, and
 * not every one takes a module, so it is one file of its own, without a hash. */
function serviceWorker(): Plugin {
  const name = "sw.js"
  // The plugin writes the words for the one build that it is in, so this one has its own.
  const own = path.resolve(import.meta.dirname, "node_modules/.letterati-sw")
  async function made() {
    await compile({ project: "./project.inlang", outdir: own })
    const built = await bundle({
      configFile: false,
      logLevel: "warn",
      publicDir: false,
      resolve: { alias: { "@/paraglide": own, ...alias } },
      build: {
        write: false,
        rolldownOptions: {
          input: path.resolve(import.meta.dirname, "src/sw.ts"),
          output: { format: "iife", entryFileNames: name },
        },
      },
    })
    const [{ output }] = [built].flat() as [Extract<typeof built, { output: unknown }>]
    return output[0].code
  }
  return {
    name: "letterati:service-worker",
    async generateBundle() {
      this.emitFile({ type: "asset", fileName: name, source: await made() })
    },
    configureServer({ middlewares }) {
      middlewares.use((req, res, next) => {
        if (req.url?.split("?")[0] !== `/${name}`) return next()
        res.setHeader("Content-Type", "text/javascript")
        res.setHeader("Cache-Control", "no-cache")
        made().then((code) => res.end(code), next)
      })
    },
  }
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
    serviceWorker(),
  ],
  resolve: { alias },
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
