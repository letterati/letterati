import { createFileRoute } from "@tanstack/react-router"

import { NoAgent } from "@/no-agent"

export const Route = createFileRoute("/")({ component: NoAgent })
