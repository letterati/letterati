import type { ReactNode } from "react"
import { cx } from "./cx.js"
import { Logo } from "./Logo.js"
import { Ornament } from "./Ornament.js"

export interface TitlePageProps {
  over?: string
  title: ReactNode
  sub?: ReactNode
  device?: "mark" | "factotum" | "flower" | null
  imprint?: string
  year?: string
  /** the title in red */
  rubric?: boolean
  framed?: boolean
  children?: ReactNode
}
/** First screens, release notes, empty states. The only thing that is centred. */
export function TitlePage({
  over,
  title,
  sub,
  device = "mark",
  imprint,
  year,
  rubric = false,
  framed = false,
  children,
}: TitlePageProps) {
  return (
    <section className={cx("lt-titlepage", framed && "lt-titlepage--framed")}>
      {over && <p className="imprint">{over}</p>}
      <h1 className={cx("title", rubric && "lt-rubric")}>{title}</h1>
      {sub && <p className="lead">{sub}</p>}
      {device && (
        <div className="lt-titlepage-device">
          {device === "mark" ? (
            <Logo cut="display" height={104} />
          ) : (
            <Ornament kind={device} size={device === "factotum" ? 132 : 84} />
          )}
        </div>
      )}
      {children && <div className="lt-titlepage-body">{children}</div>}
      {(imprint || year) && (
        <footer>
          {imprint && <p className="imprint">{imprint}</p>}
          {year && <p className="imprint">{year}</p>}
        </footer>
      )}
    </section>
  )
}
