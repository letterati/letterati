import { marks } from "@/marks"
import { CodingVendor } from "@rpc/letterati/v1/coding_agents_pb"

import type { Person } from "./mention"

/** Those there are, as everybody else has a name, a portrait and a colour. The page of a
 * terminal has them too, which listens to nothing: nothing here may ask the core. */
export const vendors: Record<string, Person & { vendor: CodingVendor }> = {
  codex: { id: "codex", vendor: CodingVendor.CODEX, name: "Codex", mark: marks.codex, hue: 160 },
  claude: {
    id: "claude",
    vendor: CodingVendor.CLAUDE,
    name: "Claude Code",
    mark: marks.claude,
    hue: 62,
  },
  antigravity: {
    id: "antigravity",
    vendor: CodingVendor.ANTIGRAVITY,
    name: "Antigravity",
    mark: marks.antigravity,
    hue: 285,
  },
  pi: { id: "pi", vendor: CodingVendor.PI, name: "Pi", mark: marks.pi, hue: 225 },
}

/** What one is called in this browser. */
export const nameOf = (vendor: CodingVendor) =>
  Object.values(vendors).find((v) => v.vendor === vendor)!.id
