# @letterati/tokens

```ts
import "@letterati/tokens/tokens.css"
import { cssVar, tokens } from "@letterati/tokens"

cssVar("ink") // "var(--lt-ink)"; a wrong name does not compile
tokens.color.rubric.night // "#f08468", for canvases, charts and wherever else CSS variables do not work
```

`tokens.css` holds three things: the variables, by day and by night; the classes for text, such as `.letter` and `.ui`; and the rules that choose the fonts by `lang`.

- **Values are changed only in `tokens.json`.** Every colour has a value for day and one for night, and its `usage` says where it belongs. A test holds every pair of text and ground to its contrast.
- `build.mjs` writes `dist/` from it and from `src/`: `lang.css` has the fonts and line breaks of each language, `work.css` the workbench, `party.css` each party's own colour. `pnpm generate` runs it, and so does Vite, also while it serves, whenever one of them changes. Do not edit `dist/`; git ignores it.
- Every variable begins with `--lt-`, so that none meets another library's. The names in `tokens.json` and `cssVar()` have no prefix.
- Colours have two layers, pigments and what they are for, and the second points at the first, as in `"waiting": "{cinnabar}"`. The interface uses only the second. Another theme then needs colours for no more than the nine states and `on-waiting`, and the interface stays as it is:

```css
[data-palette="…"] {
  --lt-waiting: …;
  --lt-on-waiting: …;
  --lt-fault: …;
}
```
