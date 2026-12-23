# @letterati/tokens

```ts
import '@letterati/tokens/tokens.css';
import { cssVar, tokens } from '@letterati/tokens';

cssVar('ink');               // 'var(--lt-ink)'，写错名字编译不过
tokens.color.rubric.night;   // '#f08468'，画布、图表、原生端等用不了 CSS 变量的地方
```

`tokens.css` 里有三样东西：变量（日、夜两套）、文字样式的类（`.letter`、`.ui` 等）、按 `lang` 切换字体的规则。

取值只在 `tokens.json` 里改。变量都带前缀 `--lt-`，不会和别的 UI 库重名。`tokens.json` 和 `cssVar()` 里的名字不带前缀。

颜色分颜料和用途两层，用途指向颜料，如 `"waiting": "{rubric}"`。界面只用用途。以后要加主题，只需另给九个状态名和 `on-waiting` 配颜色，界面不用动：

```css
[data-palette="…"] { --lt-waiting: …; --lt-on-waiting: …; --lt-fault: …; }
```
