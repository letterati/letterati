import type { Quote as Told } from "@rpc/letterati/v1/conversations_pb"

/** A line of a file that one speaks of. */
export type Quote = Pick<Told, "path" | "line" | "text" | "removed">
