/** What the programs read that a first line may name, as `lib/highlight.ts` calls it.
 * All that `bun` and `deno` run is read as TypeScript, which has JavaScript in it. */
const languages: Record<string, string> = {
  bash: "sh",
  bun: "ts",
  dash: "sh",
  deno: "ts",
  node: "js",
  php: "php",
  python: "py",
  sh: "sh",
  "ts-node": "ts",
  tsx: "ts",
  uv: "py",
  zsh: "sh",
}

/** What a command is written in: what its first line names, such as `#!python3` or
 * `#!/usr/bin/env -S uv run --script`, or else the shell's language. Nothing for a
 * program that is not known. */
export function languageOf(command: string) {
  const [, line] = /^\s*#!(.*\S)/.exec(command) ?? []
  if (!line) return "sh"
  return line
    .trim()
    .split(/\s+/)
    .map((word) => languages[word.replace(/^.*\//, "").replace(/[\d.]+$/, "")])
    .find(Boolean)
}
