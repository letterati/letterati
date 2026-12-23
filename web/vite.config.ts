import path from "node:path"

import { paraglideVitePlugin } from "@inlang/paraglide-js"
import tailwindcss from "@tailwindcss/vite"
import { tanstackRouter } from "@tanstack/router-plugin/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vitest/config"

// The core `mise run dev` starts with deploy/letterati.dev.toml.
const core = process.env.LETTERATI_CORE_URL ?? "http://127.0.0.1:7881"

export default defineConfig({
  plugins: [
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
    // The core's policy allows fonts from itself only, not inside the CSS.
    assetsInlineLimit: (file) => (file.endsWith(".woff2") ? false : undefined),
  },
  server: {
    // Where localhost resolves to ::1 first, Vite would listen there only,
    // and a port forwarded over IPv4 would find nothing.
    host: "127.0.0.1",
    port: 7882,
    strictPort: true,
    // Only calls: the generated code under rpc/ is served at /rpc/ too.
    proxy: { "^/rpc/[^/]+Service/": { target: core } },
  },
  test: { include: ["src/**/*.test.ts"] },
})
