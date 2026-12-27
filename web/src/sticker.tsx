import type { AnimationItem } from "lottie-web"
import { cn } from "cn"
import { SquareDashed } from "lucide-react"
import { type ReactNode, useEffect, useEffectEvent, useRef, useState } from "react"

import { Sticker_Format as Format } from "@rpc/letterati/v1/conversations_pb"

import { address } from "@/lib/files"
import { useCalm } from "@/lib/calm"
import { inColour } from "@/lib/emoji"
import { plain } from "@/lib/plain"
import { pieces, type Stuck, type Tagged } from "@/lib/stickers"
import { m } from "@/paraglide/messages"

interface Shown {
  of: Stuck
  /** It is not to move, wherever it stands. */
  still?: boolean
  /** What stands there when it cannot be shown. */
  instead?: ReactNode
  /** What it is, for whoever does not see it. */
  label: string
  className?: string
}

/** A sticker or a custom emoji: a picture, or something that moves, unless the user asked
 * for nothing to. */
export const Sticker = (shown: Shown) => <One key={shown.of.id} {...shown} />

function One({ of, still = false, instead, label, className }: Shown) {
  const [lost, setLost] = useState(0)
  const calm = useCalm()
  const { format = Format.STATIC } = of.sticker ?? {}
  const stands = still || calm
  const moves = format === Format.ANIMATED || format === Format.VIDEO
  const small = of.small ? ["small"] : []
  const ways = !moves ? ["whole"] : stands ? [...small, "moves"] : ["moves", ...small]
  const way = ways[lost]
  const look = cn("object-contain", className)
  const next = () => setLost(lost + 1)
  if (!way) return instead
  if (way === "moves" && format === Format.ANIMATED)
    return <Animated of={of} still={stands} label={label} className={look} lost={next} />
  if (way === "moves")
    return (
      <Playing
        of={of}
        still={stands}
        label={label}
        className={look}
        // A browser may know no such film.
        lost={next}
      />
    )
  return (
    <img
      src={address(of, way === "small" ? "?small" : "")}
      alt={label}
      loading="lazy"
      decoding="async"
      className={look}
      onError={next}
    />
  )
}

type Moving = Required<Omit<Shown, "instead">> & { lost(): void }

/** What moves out of sight costs as much as what one sees, and a long conversation has
 * many. */
function useSeen<T extends Element>(seen: (is: boolean, one: T) => void) {
  const box = useRef<T>(null)
  const told = useEffectEvent(seen)
  useEffect(() => {
    const watch = new IntersectionObserver(
      (all) => told(all.at(-1)!.isIntersecting, box.current!),
      {
        rootMargin: "200px",
      },
    )
    watch.observe(box.current!)
    return () => watch.disconnect()
  }, [])
  return box
}

function Playing({ of, still, label, className, lost }: Moving) {
  const box = useSeen<HTMLVideoElement>((is, one) => {
    if (still) return
    // It may be gone again before it began, which is no fault.
    if (is) one.play().catch(() => {})
    else one.pause()
  })
  return (
    <video
      ref={box}
      // Safari draws nothing of a film that does not play, unless it is sent to a moment
      // in it.
      src={address(of, "?play") + (still ? "#t=0.1" : "")}
      poster={of.small ? address(of, "?small") : undefined}
      loop
      muted
      playsInline
      disablePictureInPicture
      disableRemotePlayback
      preload={still ? "auto" : "metadata"}
      aria-label={label}
      className={className}
      onError={lost}
    />
  )
}

function Animated({ of, still, label, className, lost }: Moving) {
  const [seen, setSeen] = useState(false)
  const [ready, setReady] = useState(false)
  const drawn = useRef<AnimationItem>(undefined)
  const inSight = useRef(false)
  const failed = useEffectEvent(lost)
  const box = useSeen<HTMLSpanElement>((is) => {
    inSight.current = is
    if (is) setSeen(true)
    if (still) return
    if (is) drawn.current?.play()
    else drawn.current?.pause()
  })
  const from = address(of)
  useEffect(() => {
    if (!seen) return undefined
    const over = new AbortController()
    const container = box.current!
    async function begin() {
      try {
        const { draw } = await import("@/lib/lottie")
        drawn.current = await draw(from, container, still, over.signal)
        if (!still && inSight.current) drawn.current.play()
        setReady(true)
      } catch {
        if (!over.signal.aborted) failed()
      }
    }
    void begin()
    return () => {
      over.abort()
      drawn.current?.destroy()
      drawn.current = undefined
    }
  }, [seen, from, still, box])
  return (
    <span
      ref={box}
      // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- it is drawn into it
      role="img"
      aria-label={label}
      className={cn("inline-block bg-contain bg-center bg-no-repeat", className)}
      style={
        ready || !of.small ? undefined : { backgroundImage: `url("${address(of, "?small")}")` }
      }
    />
  )
}

/** A custom emoji as large as the words it stands in. */
export const Inline = ({ of: { file, text }, still }: { of: Tagged; still?: boolean }) =>
  file ? (
    <Sticker
      of={file}
      still={still}
      label={text || file.sticker?.name || m.custom_emoji()}
      instead={instead(text)}
      className="inline-block size-[1.35em] align-[-0.3em]"
    />
  ) : (
    instead(text)
  )

/** What a sticker or a custom emoji stands for, in colour: the fonts of the pages have some
 * emoji as plain signs. The fonts of emoji have figures too, which are not for a name. */
export const Sign = ({ of }: { of: string }) =>
  /\p{Extended_Pictographic}/u.test(of) ? (
    <span className="font-emoji">{inColour(plain(of))}</span>
  ) : (
    plain(of)
  )

/** For one of which nothing is known at all, a sign that there was one. */
const instead = (text: string) =>
  text ? (
    <Sign of={text} />
  ) : (
    <SquareDashed
      // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- it is a drawing in the page
      role="img"
      aria-label={m.custom_emoji()}
      className="inline-block size-[1.1em] align-[-0.15em] text-muted-foreground"
    />
  )

/** Words as somebody typed them, with their custom emoji. */
export const Typed = ({ text, emoji }: { text: string; emoji?: Stuck[] }) =>
  pieces(text, emoji).map((one, i) =>
    // oxlint-disable-next-line react/no-array-index-key -- they never change places
    typeof one === "string" ? one : <Inline key={i} of={one} />,
  )
