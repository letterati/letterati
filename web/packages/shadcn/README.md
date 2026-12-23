# @letterati/shadcn

让 shadcn/ui 和 Shiki 用上 Letterati 的颜色、字体和形状：几乎所有组件都是纸，直角；只有按钮带小软角。需要 Tailwind 4。交互和组件代码都不用改。

底层用 **Base UI**，不用 Radix。新应用按 [preview/components.json](../../preview/components.json) 配置，之后 `npx shadcn@latest add button` 装的就是 Base UI 版。`Command` 不要装：它靠 `cmdk`，会把 Radix 带进来，搜索面板用 Base UI 的 `Autocomplete` 写，做法见 `preview/src/workbench/find.tsx`。

## 新应用

在 `index.css` 里只写下面第 1 步那几行，再加 `@import "tw-animate-css"` 和 `@import "shadcn/tailwind.css"`。颜色、字体、圆角的对应关系都在 `theme.css` 里，不用再写 `@theme`。整份例子在 `preview/src/workbench/workbench.css`。

## 接到已有的应用里

1. 在 `index.css` 里引入，顺序不能换：

   ```css
   @import "tailwindcss";
   @import "@letterati/fonts-latin/index.css";
   @import "@letterati/fonts-sc/index.css"; /* 按需 */
   @import "@letterati/tokens/tokens.css" layer(components);
   @import "@letterati/react/styles.css" layer(components); /* 用到 @letterati/react 时 */
   @import "@letterati/shadcn/theme.css";
   ```

2. 删掉 shadcn 生成的 `:root { … }` 和 `.dark { … }` 两段颜色，`@custom-variant dark` 那一行，以及 `@theme inline` 里的 `--font-*` 和 `--radius-*`。留着的话会盖过这里的。
3. 切换日夜时，在 `<html>` 上写 `data-theme="day"` 或 `"night"`，`dark:` 也跟着它走。跟随系统时要自己算出是哪一个再写上。
4. 在 `<html>` 上写 `data-density="work"`。`<html lang>` 要写对，字体靠它。

`tokens.css` 和 `styles.css` 要放在同一层，而且 `tokens.css` 在前：工作台里有几处字号由后者改小，分开放就改不动了。

等宽字体用 JetBrains Mono，这里不带文件，请自己装 `@fontsource-variable/jetbrains-mono`。中文界面字体默认用系统的；想在各种设备上都一样，就自带一份，并把它写进 `--lt-font-ui`。

## 状态色要逐处换名

shadcn 只有一个 `destructive`，很多应用又自己加了 `success`、`warning`。它们按严重程度分，这里按**要不要人出手**分，所以不能整体替换，要看每一处在说什么：

| 原来          | 这一处在说                         | 换成                                     |
| ------------- | ---------------------------------- | ---------------------------------------- |
| `warning`     | 等你批准、等你回答                 | `waiting`，实心标签上的字用 `on-waiting` |
| `warning`     | 额度快满、不确定是否送达           | `caution`                                |
| `destructive` | 没有送达、连不上、登录过期、填错了 | `stuck`                                  |
| `destructive` | 删除、移出、停止                   | `danger`（`destructive` 已经指向它）     |
| `destructive` | 某一步失败的记录、已拒绝           | `fault`                                  |
| `destructive` | diff 里删掉的行                    | `removed`                                |
| `success`     | 正在做 / 做完了、已连接 / 新增的行 | `working` / `done` / `added`             |

写作 `text-waiting`、`bg-fault/10`、`border-stuck`。分不清 `stuck` 和 `fault` 时问：不动手，会不会一直卡着，或者丢东西？会就是 `stuck`。

## 代码高亮

```ts
import { letteratiDay, letteratiNight } from "@letterati/shadcn/shiki"
```

当作普通的 Shiki 主题传进去。只用墨和两种蓝，没有红色。
