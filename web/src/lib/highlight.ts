import type { LanguageRegistration } from "@shikijs/primitive"

import { coloured, type Piece, type Written } from "./shiki"

type Grammar = () => Promise<{ default: LanguageRegistration[] }>

/** What each grammar is asked for by: the ends of files, whole names of files, and
 * what is written behind the fence of a block. Each is a file that is loaded with
 * the first code in it. */
const grammars: [string, Grammar][] = [
  [
    "bash sh shell zsh shellscript console bashrc zshrc",
    () => import("@shikijs/langs/shellscript"),
  ],
  // The grammar of C++ alone is half a megabyte, and that of C reads most of it.
  ["c h cpp c++ cc cxx hpp hh", () => import("@shikijs/langs/c")],
  ["css", () => import("@shikijs/langs/css")],
  ["diff patch", () => import("@shikijs/langs/diff")],
  ["docker dockerfile containerfile", () => import("@shikijs/langs/docker")],
  ["env dotenv", () => import("@shikijs/langs/dotenv")],
  ["go golang", () => import("@shikijs/langs/go")],
  ["graphql gql", () => import("@shikijs/langs/graphql")],
  ["hcl tf tfvars terraform", () => import("@shikijs/langs/hcl")],
  ["html htm", () => import("@shikijs/langs/html")],
  ["ini conf cfg properties", () => import("@shikijs/langs/ini")],
  ["java", () => import("@shikijs/langs/java")],
  ["js javascript mjs cjs jsx", () => import("@shikijs/langs/javascript")],
  ["json jsonc json5", () => import("@shikijs/langs/json")],
  ["kt kts kotlin", () => import("@shikijs/langs/kotlin")],
  ["make makefile mk", () => import("@shikijs/langs/make")],
  ["md markdown mdx", () => import("@shikijs/langs/markdown")],
  ["nginx", () => import("@shikijs/langs/nginx")],
  ["php", () => import("@shikijs/langs/php")],
  ["proto protobuf", () => import("@shikijs/langs/proto")],
  ["py python pyi", () => import("@shikijs/langs/python")],
  ["rs rust", () => import("@shikijs/langs/rust")],
  ["scss", () => import("@shikijs/langs/scss")],
  ["sql", () => import("@shikijs/langs/sql")],
  ["swift", () => import("@shikijs/langs/swift")],
  ["toml", () => import("@shikijs/langs/toml")],
  ["tsx", () => import("@shikijs/langs/tsx")],
  ["ts typescript mts cts", () => import("@shikijs/langs/typescript")],
  ["xml svg", () => import("@shikijs/langs/xml")],
  ["yaml yml", () => import("@shikijs/langs/yaml")],
]
const named = new Map(
  grammars.flatMap(([names, grammar]) => names.split(" ").map((name) => [name, grammar] as const)),
)

/** The grammar for a file by its path, or for a block by what its fence says, such
 * as `go`, `ts:src/a.ts` or `js{1,3}`. */
export const grammarOf = (of: string) =>
  named.get(
    of
      .toLowerCase()
      .replace(/^.*[/.]/, "")
      .split(/[\s:{,]/)[0]!,
  )

/** The rows of a file, a diff or a block in their colours, in parts of `most`, or
 * nothing where the language is not known. */
export async function highlight(rows: Written[], of: string): Promise<Piece[][][] | undefined> {
  const grammar = await grammarOf(of)?.()
  return grammar && coloured(rows, grammar.default)
}
