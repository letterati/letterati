# @letterati/react

```tsx
import "@letterati/fonts-latin/index.css"
import "@letterati/fonts-sc/index.css" // 需要哪种语言就加哪一个：sc tc jp kr
import "@letterati/tokens/tokens.css"
import "@letterati/react/styles.css"
import { Letter, Request } from "@letterati/react"

export function Thread() {
  return (
    <>
      <Letter
        from={{ name: "Ferney", standing: "agent", place: "在你的 Mac mini 上" }}
        date="9:20"
        notes={["新租约，第 9 条。"]}
      >
        <p>
          通知期从 1 个月变成了 3 个月。
          <Letter.Cite n={1} />
        </p>
      </Letter>
      <Request
        who="Ferney"
        ask="写信给 Halvorsen，提议改为 2 个月？"
        primary="寄出"
        secondary="先改改"
        onAllow={send}
      />
    </>
  )
}
```

- React 18 或更高。没有别的运行时依赖。
- 语言看 `<html lang="zh-Hans">`；页面里局部换语言用 `<Lang value="ja">`。服务端渲染时请用 `Lang` 包住，否则首屏的自带文字是英文。
- 主题看 `<html data-theme="day">` 或 `night`；不写就跟随系统。
- `tokens.css` 会给页面设好底色与文字色，标志和组件跟着文字色走。自己给 `body` 设颜色时用 `var(--lt-paper)` 与 `var(--lt-ink)`。
- 组件自带的文字在 `strings` 里，可以改，也可以加语言。

写界面的规则在 [AGENTS.md](AGENTS.md)，每个组件的用法在仓库的 `design-system/components/`。
