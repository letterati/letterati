/** The few words the components bring with them. Add a language by adding a key; every key is required. */
export interface Words {
  person: string
  agent: string
  /** between the parts of a byline */ join: string
  note(n: number): string
  letterFrom(name: string): string
  asks(who: string): string
  awaits: string
  settled: string
  allow: string
  decline: string
  on: string
  off: string
  writing: string
  awaiting: string
  sent: string
  done: string
  failed: string
  /** a message's own words */ messageFrom(name: string): string
  yourMessage: string
  whisper: string
  between: string
  to(name: string): string
  placeholder: string
  send: string
  letters: string
}

export const strings: Record<string, Words> = {
  en: {
    person: "person",
    agent: "agent",
    join: ", ",
    note: (n) => `note ${n}`,
    letterFrom: (n) => `Letter from ${n}`,
    asks: (w) => `${w} asks your leave`,
    awaits: "Awaits your word",
    settled: "Settled",
    allow: "Allow it",
    decline: "Not this time",
    on: "Yes",
    off: "No",
    writing: "is writing",
    awaiting: "awaits your word",
    sent: "sent",
    done: "done",
    failed: "not delivered",
    messageFrom: (n) => `Message from ${n}`,
    yourMessage: "Your message",
    whisper: "whispered",
    between: " and ",
    to: (n) => `To ${n}`,
    placeholder: "Write as you would to a friend",
    send: "Send",
    letters: "Letters",
  },
  "zh-Hans": {
    person: "人",
    agent: "Agent",
    join: "，",
    note: (n) => `注 ${n}`,
    letterFrom: (n) => `${n} 的来信`,
    asks: (w) => `${w} 等你决定`,
    awaits: "等你一句话",
    settled: "已定",
    allow: "可以",
    decline: "这次不用",
    on: "开",
    off: "关",
    writing: "正在写",
    awaiting: "等你一句话",
    sent: "已寄出",
    done: "已办妥",
    failed: "未送达",
    messageFrom: (n) => `${n} 的消息`,
    yourMessage: "你的消息",
    whisper: "悄悄话",
    between: "、",
    to: (n) => `致 ${n}`,
    placeholder: "像给朋友写信那样写",
    send: "寄出",
    letters: "信件",
  },
  "zh-Hant": {
    person: "人",
    agent: "Agent",
    join: "，",
    note: (n) => `註 ${n}`,
    letterFrom: (n) => `${n} 的來信`,
    asks: (w) => `${w} 等你決定`,
    awaits: "等你一句話",
    settled: "已定",
    allow: "可以",
    decline: "這次不用",
    on: "開",
    off: "關",
    writing: "正在寫",
    awaiting: "等你一句話",
    sent: "已寄出",
    done: "已辦妥",
    failed: "未送達",
    messageFrom: (n) => `${n} 的訊息`,
    yourMessage: "你的訊息",
    whisper: "悄悄話",
    between: "、",
    to: (n) => `致 ${n}`,
    placeholder: "像給朋友寫信那樣寫",
    send: "寄出",
    letters: "信件",
  },
  ja: {
    person: "人",
    agent: "エージェント",
    join: "、",
    note: (n) => `注 ${n}`,
    letterFrom: (n) => `${n}からの手紙`,
    asks: (w) => `${w}が返事を待っています`,
    awaits: "お返事待ち",
    settled: "決定済み",
    allow: "許可する",
    decline: "今回は見送る",
    on: "入",
    off: "切",
    writing: "執筆中",
    awaiting: "お返事待ち",
    sent: "送信済み",
    done: "完了",
    failed: "未送達",
    messageFrom: (n) => `${n} のメッセージ`,
    yourMessage: "あなたのメッセージ",
    whisper: "耳打ち",
    between: "、",
    to: (n) => `${n} へ`,
    placeholder: "友人に宛てるように書いてください",
    send: "送る",
    letters: "手紙",
  },
  ko: {
    person: "사람",
    agent: "에이전트",
    join: ", ",
    note: (n) => `주 ${n}`,
    letterFrom: (n) => `${n}의 편지`,
    asks: (w) => `${w}, 답을 기다립니다`,
    awaits: "답을 기다립니다",
    settled: "결정됨",
    allow: "허락하기",
    decline: "이번에는 안 함",
    on: "켬",
    off: "끔",
    writing: "쓰는 중",
    awaiting: "답을 기다림",
    sent: "보냄",
    done: "완료",
    failed: "전달되지 않음",
    messageFrom: (n) => `${n}의 메시지`,
    yourMessage: "내 메시지",
    whisper: "귓속말",
    between: ", ",
    to: (n) => `${n}에게`,
    placeholder: "친구에게 쓰듯이 적어 보세요",
    send: "보내기",
    letters: "편지",
  },
}

/** 'zh-TW' → 'zh-Hant', 'ja-JP' → 'ja', anything unknown → 'en'. */
export function wordsFor(lang: string | undefined): Words {
  const en = strings.en!
  if (!lang) return en
  if (strings[lang]) return strings[lang]
  const t = lang.toLowerCase()
  if (t.startsWith("zh"))
    return strings[/^zh-(hant|tw|hk|mo)/.test(t) ? "zh-Hant" : "zh-Hans"] ?? en
  return strings[t.split("-")[0]!] ?? en
}
