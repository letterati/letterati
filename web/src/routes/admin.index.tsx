import { createFileRoute, Navigate } from "@tanstack/react-router"

import { AdminSide } from "@/admin-side"
import { usePhone } from "@/lib/look"

export const Route = createFileRoute("/admin/")({ component: Home })

/** On a phone the list of pages; elsewhere that stands beside each of them. */
function Home() {
  return usePhone() ? <AdminSide /> : <Navigate to="/admin/providers" replace />
}
