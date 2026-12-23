"use client"
import {
  createContext,
  useContext,
  useSyncExternalStore,
  type ElementType,
  type HTMLAttributes,
  type ReactNode,
} from "react"
import { wordsFor } from "./strings.js"

const LangContext = createContext<string | null>(null)

const subscribe = (changed: () => void) => {
  const o = new MutationObserver(changed)
  o.observe(document.documentElement, { attributes: true, attributeFilter: ["lang"] })
  return () => o.disconnect()
}
const pageLang = () => document.documentElement.lang || "en"

/** Words from the nearest <Lang>, else from <html lang>. On the server, without a <Lang>, they are English until hydration. */
export function useWords() {
  const given = useContext(LangContext),
    page = useSyncExternalStore(subscribe, pageLang, () => "en")
  return wordsFor(given ?? page)
}

export interface LangProps extends HTMLAttributes<HTMLElement> {
  /** 'en' | 'zh-Hans' | 'zh-Hant' | 'ja' | 'ko'. 'zh-CN', 'zh-TW', 'zh-HK' and the like work too. */
  value: string
  as?: ElementType
  children?: ReactNode
}
/** Sets typefaces, punctuation and the components' own words in one go. Not needed when the whole page is one language: write <html lang>. */
export function Lang({ value, as: Tag = "div", children, ...rest }: LangProps) {
  return (
    <LangContext.Provider value={value}>
      <Tag lang={value} {...rest}>
        {children}
      </Tag>
    </LangContext.Provider>
  )
}
