# @letterati/shadcn

Gives shadcn/ui and Shiki the colours, type and shapes of Letterati: nearly every component is paper and square, and only buttons have a small soft corner. It needs Tailwind 4. The components and what they do stay as they are.

It stands on **Base UI**, not Radix. Do not add `command`: it is built on `cmdk`, which brings Radix in. A panel to search in is written with the `Autocomplete` of Base UI.

## How the page takes it in

`src/index.css` of the Web UI imports it, and the order matters: Tailwind, `tokens.css` and `styles.css` of `@letterati/react` in one layer, then `theme.css`.

- `tokens.css` and `styles.css` share a layer, with `tokens.css` first: in the workbench the second makes some sizes of the first smaller, and from another layer it could not.
- `theme.css` already says what each colour, font and corner of shadcn/ui is. When `shadcn add` writes `:root { … }` or `.dark { … }` with colours, a `@custom-variant dark`, or `--font-*` and `--radius-*` in an `@theme inline`, take them out: they would win over it.
- Day and night are `data-theme="day"` or `"night"` on `<html>`, and `dark:` follows. To follow the system, find out which of the two it is and write that.
- `<html>` has `data-density="work"`, and a right `lang`, which the fonts depend on.
- The monospaced font is JetBrains Mono, which is not part of this package but comes from `@fontsource-variable/jetbrains-mono`. The Chinese of the interface is in the system's font; to have it the same on every device, bring one along and put it into `--lt-font-ui`.

## States are named place by place

shadcn/ui has only `destructive`, and many apps add `success` and `warning`. Those go by how grave something is; here it counts **whether a person has to act**. So they cannot be replaced all at once: look at what each place says.

| Was           | What it says there                                                            | Becomes                                              |
| ------------- | ----------------------------------------------------------------------------- | ---------------------------------------------------- |
| `warning`     | waits for your approval or your answer                                        | `waiting`; the text on a solid label is `on-waiting` |
| `warning`     | a quota nearly full, a delivery that is not certain                           | `caution`                                            |
| `destructive` | not delivered, no connection, a login that expired, a field filled in wrongly | `stuck`                                              |
| `destructive` | delete, remove, stop                                                          | `danger` (`destructive` already points at it)        |
| `destructive` | the record of a step that failed, something declined                          | `fault`                                              |
| `destructive` | lines removed in a diff                                                       | `removed`                                            |
| `success`     | being done / finished, connected / lines added                                | `working` / `done` / `added`                         |

They are written `text-waiting`, `bg-fault/10`, `border-stuck`. When `stuck` and `fault` are hard to tell apart, ask: if nobody does anything, does it stay stuck for good, or is something lost? Then it is `stuck`.

## Highlighting code

```ts
import { letteratiDay, letteratiNight } from "@letterati/shadcn/shiki"
```

Pass them to Shiki like any other theme. They use only ink and two blues, and no red. Where the page changes between day and night by itself, one of them is enough: `text-code-keyword` and `text-code-value` are the same colours as classes, and follow the theme.

## Changing this package

What looks wrong in a component of `src/ui` is put right in `src/theme.css`, never in the component. It takes every value from the tokens and has no colour of its own.
