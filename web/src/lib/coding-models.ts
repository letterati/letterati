import { m } from "@/paraglide/messages"
import type { CodingModel } from "@rpc/letterati/v1/coding_agents_pb"

import { plain } from "./plain"

export type Model = Pick<CodingModel, "id" | "name" | "provider" | "efforts">

/** What a coding agent uses on a machine as long as nothing is chosen, and what
 * there is to choose from. */
export interface Offer {
  model: string
  effort: string
  models: Model[]
}

/** Those through whom a coding agent reaches models, which it knows by an id.
 * One that is not here is shown by that. */
const providers: Record<string, string> = {
  "amazon-bedrock": "Amazon Bedrock",
  anthropic: "Anthropic",
  cerebras: "Cerebras",
  deepseek: "DeepSeek",
  fireworks: "Fireworks",
  "github-copilot": "GitHub Copilot",
  google: "Google",
  "google-vertex": "Google Vertex AI",
  groq: "Groq",
  huggingface: "Hugging Face",
  minimax: "MiniMax",
  mistral: "Mistral",
  moonshotai: "Moonshot AI",
  openai: "OpenAI",
  openrouter: "OpenRouter",
  xai: "xAI",
  zai: "Z.ai",
}
export const providerName = (id: string) => plain(providers[id] ?? id)

/** One that is chosen without being among those there are. */
export const unlisted = (id: string): Model => ({ id, name: id, provider: "", efforts: [] })

/** One line of the menu: a model, or a provider whose models are shown once it
 * is pressed. */
export type Row = Model & { folded?: number }
export interface Group {
  value: string
  label?: string
  items: Row[]
}

/** With fewer one sees them all at once: there is nothing to search or fold. */
export const many = 8

/** Whether every word that was typed is in it somewhere. */
function fits({ id, name, provider }: Model, typed: string) {
  const all = `${name} ${id} ${providerName(provider)}`.toLowerCase()
  return typed
    .toLowerCase()
    .split(/\s+/)
    .every((word) => all.includes(word))
}

/** The models as the menu shows them: those used lately, then the others by whom they
 * are reached through, each in one place. A provider with very many is folded into one line below
 * the others, unless it is the only one. */
export function arrange(
  models: Model[],
  {
    typed = "",
    lately,
    unfolded = [],
  }: {
    typed?: string
    /** The ids of those used lately, the latest first. */
    lately: string[]
    /** The providers that were pressed. */
    unfolded?: string[]
  },
): Group[] {
  const words = typed.trim()
  const found = words ? models.filter((o) => fits(o, words)) : models
  // Those with few come first: behind one with hundreds nobody finds them.
  const by = [...Map.groupBy(found, (o) => o.provider)].toSorted(
    ([, a], [, b]) => a.length - b.length,
  )
  const crowd = (all: Model[]) => all.length > many && by.length > 1 && !words
  const folds = ([provider, all]: [string, Model[]]) => crowd(all) && !unfolded.includes(provider)
  const few = by.flatMap(([, all]) => (crowd(all) ? [] : all))
  // What is in sight at once as it is does not have to come first.
  const seen = few.length > many ? [] : few
  const used = words
    ? []
    : lately.flatMap((id) => models.filter((o) => o.id === id && !seen.includes(o)))
  const others = (all: Model[]) => all.filter((o) => !used.includes(o))
  return [
    { value: "lately", label: m.coding_model_recent(), items: used },
    ...by
      .filter((of) => !folds(of))
      .map(([provider, items]) => ({
        value: `from ${provider}`,
        // Without a name they would seem to go on with those used lately.
        label: providerName(provider) || (used.length > 0 ? m.coding_model_others() : ""),
        items: others(items),
      })),
    {
      value: "folded",
      items: by.filter(folds).map(([provider, all]) => ({
        id: `folded ${provider}`,
        name: providerName(provider),
        provider,
        efforts: [],
        folded: others(all).length,
      })),
    },
  ].filter((g) => g.items.length > 0)
}
