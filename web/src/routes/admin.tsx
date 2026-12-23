import { createFileRoute, Outlet, useLocation } from "@tanstack/react-router"

import { AdminSide } from "@/admin-side"
import { Frame } from "@/frame"
import { Missing } from "@/missing"

export const Route = createFileRoute("/admin")({ component: Admin, notFoundComponent: Missing })

function Admin() {
  const listed = useLocation({ select: (l) => /^\/admin\/?$/.test(l.pathname) })
  return (
    <Frame side={<AdminSide />} listed={listed}>
      <Outlet />
    </Frame>
  )
}
