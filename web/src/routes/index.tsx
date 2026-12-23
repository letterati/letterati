import { createFileRoute } from "@tanstack/react-router"

import { FirstLetter } from "@/first-letter"

export const Route = createFileRoute("/")({ component: FirstLetter })
