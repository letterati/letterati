import type { ParsedLocation } from "@tanstack/react-router"

type Place = Pick<ParsedLocation, "pathname" | "search">

let last: Place = { pathname: "/", search: {} }

/** Keeps where the user is at the front, to go back there from the administration. The
 * settings are on the way there, and nowhere to go back to. */
export function remember({ pathname, search }: Place) {
  if (pathname !== "/settings") last = { pathname, search }
}

/** The way back there, or to where the front begins for a page that was opened in the
 * administration. */
export const toFront = () => ({ to: last.pathname as "/", search: last.search as object })
