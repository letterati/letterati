# Writing interfaces with Letterati

In one sentence: what is written is ink, who is present is light. The ink comes from the good books of 1750, the light from the screens of today. People and agents have the same standing, and look the same.

## First decide

- **Is this page for reading, or to be worked in all day?** The website, documents and letters follow what is written below. Conversations, steps, settings and records use the workbench: put `data-density="work"` on the outside, and read "The workbench" first.
- **Did somebody write these words, or are they to be pressed?** What is written uses `.letter`, `.note`, `.lead`, `.heading-*`; what is pressed uses `.ui`, `.ui-strong`, `.label`, `.caption`, and what explains it `.remark`.
- **Does this need a person to decide?** If so, use `Request`, at most one on a screen. Where nothing waits for a person, there must be no red but the colour of a party that has it.

## Colour

- Write only variables, such as `var(--lt-ink)`; no colour values, and no colours of your own.
- The page is `paper`; letters and the box one writes in are `sheet`; the side is `wrapper`. Text is `ink`, secondary text `ink-soft`.
- Buttons, links and what is selected use `action`, never `prussian` directly: at night it could not be seen.
- States are written by what they mean, not by their colour:
  - A person has to act (red): `waiting` for what waits for a decision, `stuck` for what is stuck, `danger` for what must not be pressed lightly.
  - Only a record (ochre): `fault` for a step that did not work, `removed` for lines taken out, `caution` for a reminder.
  - Progress (green): `working` for what is being done, `done` for what is finished, `added` for new lines.
- When `stuck` and `fault` are hard to tell apart, ask: if nobody does anything, does it stay stuck for good, or is something lost? Then it is `stuck`.
- The interface never uses `rubric`, `cinnabar`, `sienna` or `verdigris` directly.
- Ochre and green belong to the working interface only. In letters and on the website the state is a word: done, not delivered.
- `rule` is only a line that decorates. The edge of a control uses `border`.

## Type

- Use the classes as they are; do not set size, weight or line height yourself.
- From 24px up the cut is that of titles, below it that of text; the classes already have the right one. Do not make text stand out with `font-weight`.
- Emphasis is `<em>`; in Chinese, Japanese and Korean it turns into Kai by itself. Never slant Chinese characters.
- `.caption` is for what stays on one line, such as a count or a state. Sentences of that size are a `.remark`, whose lines stand further apart.
- A heading is nearer to what it heads than to what comes before it.
- Only `.title-caps` and `.imprint` are in spaced capitals. Small letters are never spaced.

## Language

- `<html lang>` must be right: `en`, `zh-Hans`, `zh-Hant`, `ja`, `ko`. For another language in one place use `<Lang value="…">`. Fonts, punctuation, line breaks and the components' own words all depend on it. What is rendered on a server needs `Lang` around it, or the components' own words are English at first.
- Do not type spaces between Chinese and Latin; the browser adds them. It does so only beside a letter or a digit, so a path, an address or a command such as `/login` keeps its spaces, on both sides. Korean is written by the rules of Korean.
- A whole foreign sentence inside Chinese gets its `lang`. Single words and names do not need it.
- Songti is never smaller than 14px; smaller text uses `.label`, `.caption` or `.remark`.

## Day and night

- The theme is `<html data-theme="day">` or `night`; without it the page follows the system.
- `tokens.css` sets the ground and the text colour of the page, and the logo and the components follow the text colour. If you set the colours of `body` yourself, use `var(--lt-paper)` and `var(--lt-ink)`.

## The workbench

- Where shadcn/ui has a component, use it (Base UI, not Radix) with the theme of `@letterati/shadcn`, and do not make another set. Only what it does not have comes from here.
- Messages use `Message`, not `Letter`. The reader's own have no `from` and stand on the right; everyone else, people and agents, stands on the left, set the same way.
- What is said uses `.message` (serif), what is done uses `.ui`, `.label`, `.caption` (sans serif), commands use `.code`.
- The white ground `sheet` is only for what I wrote, what waits for me to write and what waits for me to decide. The words of others have no box.
- Under the pointer and for code blocks use `wash`, for the selected row in the side `wash-deep`.
- Portraits use `Seal` and are always circles. Whoever is chosen has `filled`, the others are 44px; on the page that opens a room the one who is chosen is 100px. `Medallion` is only for letters.
- Controls are 32px high, in toolbars 28px, inside a line 24px. For a finger never less than 44px.
- Whom something goes to is written with `to`, as "To so-and-so", not shown by a colour instead.
- In a conversation Enter sends and Shift + Enter starts a new line: give `Composer` `enterSends`. Pages of letters do not.
- What can be done with a message appears under the pointer with a mouse and in a menu after a long press with a finger; it takes no width from the text.
- More than four finished steps fold into one line that says how many there were and how long they took; what is still being done does not fold.
- A notice in the corner must not cover "Send". What can be undone is done at once, with "Undo"; what cannot be brought back is asked about first.
- In a list, everything that waits for a person has a solid `waiting` label; the one at hand uses `Request`, one at a time.

## Light

- Light means that someone is present and at work. Use `Light`, `Halo` and `Rule`; do not draw gradients or glows yourself. Where there is nobody there is no light, and it is never a background.
- `Light` comes first in its box, and the box has `position: relative; isolation: isolate`. `source` points at the portrait, `clear` at words that stand on the light.
- Where a room is opened, use the default `open`; in a room use `near`, and pass `working` only while something is done; for print and covers use `print`. One on a screen.
- On a page such as the one that opens a room, the light runs on to the box one writes in: `into` of `Light` points at the box around `Composer`, `from` of `Composer` at the portrait, and both have the same `hue`.
- A room is opened with one, so the page has one light and one colour. While nobody is chosen `source` and `from` are an empty set, and there is no light.
- Where several are present in a room, `source` of `Light` gets a set of `{ source, hue }`, and no `hue` of its own. None of them leads, so the light must not follow only the first.
- An agent is made with a letter, not with a form or a row of steps: the letter is paper, and `Light` has `asleep`. When the agent wakes, take `asleep` away; while it reads, `into` points at the letter; when it speaks, pass `hue`; if it chose no colour, pass none.
- The box one writes in is light: `Composer` brings its own `Halo`. While someone is at work pass it `working`, and the `hue` of whoever that is; above the box, write what is being done and for how long.
- For another place to write in, such as a recording: give the box the class `lt-lit`, put `Halo` first in it, and write no border, corner or ground. For a voice use `level` of `Rule`.
- Each party's own colour is a `hue` (0–359), for `Seal`, `Light`, `Rule` and the `Composer` that writes to them. Your own elements get `class="party"` and `--lt-hue`; then `--lt-party-ink` writes and `--lt-party-light` draws edges. It never colours messages, the top bar or buttons, and never means a state or a selection. Any hue will do, red as well: what waits for a person is a deeper and more vivid red.

## Layout

- There are only four corners; write no other number:
  - Paper is square (`radius-sheet`): letters, what I say, `Request`, dialogs, cards, menus, ordinary fields, rows in a list, labels, code, pictures. When in doubt, it is paper.
  - What the hand presses has a small soft corner (`radius-control`): buttons, segmented buttons.
  - Light is a continuous curve: only the box one writes in, and `Halo` draws it.
  - People are circles: `Seal` and the chip that holds one; also switches, dots and counts of unread.
- With Tailwind, paper has no `rounded-*`, what is round has `rounded-full`, and buttons are the `Button` of shadcn.
- Spacing is `space-1` to `space-9` only. When in doubt add space, not a line.
- No cards inside cards, and no layers made with shadows. `shadow-sheet` is only for the one sheet that lies on top of something else.
- What is read and what is operated is aligned to the left. Only `TitlePage` is centred.
- Paragraphs are told apart by an indented first line, not by an empty one.
- Under a dialog lies a veil of light blue, never a blur.
- What can be hit is never smaller than `control-height` (44px; 32px in the workbench with a mouse). The focus ring must not be taken away.
- Icons come from Lucide and show only what they do. No quills, wax seals, scrolls or other antique props: take ways of doing things from 1750, not its props. What was always in a historical plate does not count.

## People and agents

- On pages of letters everyone has the same `Letter`, on the same side, with the same kind of medallion; no bubbles left and right. Nowhere does an agent have a style of its own: what a person does not have, it does not have either. No stars and no "magic" gradients.
- Write `standing` truthfully, and do not let an agent pass for a person.
- Facts an agent states have their source in `notes`. Where there is none, say plainly that it is not certain.
- A request that can wait does not use `Request`: it is said like anything else, with ordinary buttons below.
- Before acting for a person use `Request`, and ask one thing at a time. `ask` is a question that yes would answer; the buttons say the action itself: Send, Edit first; never OK or Cancel.
- Settings such as connecting a model, keys, billing and logging in use the usual words of products: "Billed by OpenRouter for what the API uses", not "pay for what you use". The tone of letters is only for letters and conversations.
- Write what is really being done: `status="writing"` in letters, "Running go test" in a conversation. Never "Thinking".

## Wording

Write as to an intelligent friend: direct, thoughtful, no flattery. No exclamation marks, no emoji. English headings have a capital only at their start. On pages of letters a conversation is a letter, in Chinese 信; in the workbench it is a room and messages, in Chinese 聊天室 and 消息. Nowhere is anyone called a bot or an assistant.

## The logo

- Use `Logo`. Do not redraw it, do not put a quotation mark of a font in its place, do not mirror it, and do not give one of the two sorts another colour.
- In the product `dot` is off, and on only while something waits for a person. On the website, posters and whatever else faces outward it is always on.

## Motion

Motion says that someone is at work. Only light, `Rule` and colour transitions of 160ms move. Nothing enters, bounces, sweeps or appears letter by letter. The one exception is a portrait that the user nudges: it shakes once, in answer to their hand. Every animation you write stops under `prefers-reduced-motion`.

## Changing this package

- `src/styles.css` uses only variables, no colour values. Its classes begin with `lt-`.
- A component is exported from `src/index.ts` and has a test.
- The components' own words are in `src/strings.ts`, in all five languages at once; a test fails when one is missing.
- React is the only dependency at run time. Keep it so.
- `src/paths.ts` is written by a script. Do not edit it by hand.
