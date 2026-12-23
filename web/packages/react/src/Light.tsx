"use client"
/* oxlint-disable react/refs, react-hooks/exhaustive-deps, react/exhaustive-effect-dependencies --
   Each light is drawn by one loop that lives as long as its canvas. A render
   leaves what it was given in a ref for the next frame to read, and an effect
   runs for what should wake the loop or send a wave, not for all it reads. */
import { useEffect, useRef, type CSSProperties, type RefObject } from "react"
import { contour, type Point } from "./contour"
import { cx } from "./cx"
import { engrave, seedOf, stream } from "./engrave"

type Place = RefObject<Element | null>
const still = () => matchMedia("(prefers-reduced-motion: reduce)").matches
const mix = (a: number, b: number, k: number) => a + (b - a) * k
/** Canvas pixels to one CSS pixel. Twice what the screen has: a line that swells by less than a pixel would otherwise do it in steps. */
const grain = () => Math.min(4, Math.max(2, (devicePixelRatio || 1) * 2))

export interface LightProps {
  /** Whose light it is: the portrait of whoever is present. When it points at another one, the light goes there. */
  source: Place
  /** 0–359, the party's own colour. Leave it out for plain ink. */
  hue?: number
  /** The party's name. Each name draws folds of its own. */
  name?: string
  /** `open` fills the page on which a room is opened. `near` is a crescent beside a small portrait in a room, there only while its owner works. `print` is one ink and still, for covers. */
  kind?: "open" | "near" | "print"
  /** its owner is doing something: the line moves */
  working?: boolean
  /** For `open`: its owner has not woken yet. The line is only engraved, close round the portrait, and stands still; each new `name` is engraved afresh. Taken away, it slowly begins to run. */
  asleep?: boolean
  /** Sends one wave whenever it changes, such as with the text being written: out of the box, if there is one, up to the portrait. */
  stir?: unknown
  /** Words that stand on the light. The line goes round them. Two places at most, the lower one second. */
  clear?: Place | readonly [Place, Place]
  /** The box one writes in, for `open`, or the letter its owner is reading. The line leaves the portrait, spreads over the box and goes round it. */
  into?: Place
  className?: string
}
/** The light of whoever is present. Put it first in a positioned box with `isolation: isolate`; it fills the box and lies behind the rest. Decoration: whatever it says must also stand in words. */
export function Light({ className, ...props }: LightProps) {
  const canvas = useRef<HTMLCanvasElement>(null),
    now = useRef(props),
    beats = useRef<(readonly [at: number, box: number])[]>([]),
    wake = useRef(() => {}),
    first = useRef(true)
  now.current = props
  const beat = (box: number) => {
    const at = performance.now()
    if (!first.current && at - (beats.current.at(-1)?.[0] ?? 0) > 150)
      beats.current = [...beats.current.slice(-5), [at, box]]
  }
  useEffect(() => beat(props.into ? 1 : 0), [props.stir])
  const anew = useRef(false)
  useEffect(() => {
    if (now.current.asleep) anew.current = true
    else beat(0)
    first.current = false
  }, [props.name])
  useEffect(() => wake.current())
  useEffect(() => {
    const c = canvas.current!
    let pen = engrave(c),
      id = 0,
      last = 0,
      tick = 0,
      night = false,
      fresh = true,
      drawn = 0,
      fall = 0,
      drift = performance.now() / 1000,
      slept = false,
      roused = -1e9,
      was: { el: Element | null; left: number; top: number } | undefined,
      room: Element | null = null,
      lag = [0, 0, 0, 0]
    const cur = {
      x: 0,
      y: 0,
      reach: 0,
      hole: 50,
      oval: 1,
      pitch: 4.4,
      thick: 1,
      energy: 0,
      hue: 0,
      colour: 0,
      join: 0,
    }
    let held: readonly [number, number, number, number] | undefined
    const bend = 22
    const plain = () => c.classList.toggle("lt-light--plain", !pen)
    plain()
    const frame = (time: number) => {
      id = 0
      const p = now.current,
        kind = p.kind ?? "open",
        quiet = kind === "print" || still(),
        dt = Math.min(0.05, (time - last) / 1000)
      last = time
      if (quiet) beats.current = []
      else beats.current = beats.current.filter((b) => time - b[0] < 3000)
      const box = c.getBoundingClientRect(),
        el = p.source.current,
        s = el?.getBoundingClientRect(),
        [c1, c2] = p.clear && "current" in p.clear ? [p.clear] : (p.clear ?? []),
        words = c1?.current?.getBoundingClientRect(),
        below = c2?.current?.getBoundingClientRect(),
        into = kind === "open" ? p.into?.current : null,
        field = into?.getBoundingClientRect()
      if (field) {
        const at = [
            field.left - box.left + field.width / 2,
            field.top - box.top + field.height / 2,
            field.width / 2,
            field.height / 2,
          ] as const,
          fade = quiet || !pen ? 0 : Math.exp(-dt * 6)
        lag =
          held && room && room !== into ? at.map((v, i) => held![i]! - v) : lag.map((v) => v * fade)
        held = [at[0] + lag[0]!, at[1] + lag[1]!, at[2] + lag[2]!, at[3] + lag[3]!]
      } else lag = [0, 0, 0, 0] // from one box to the next it flows, it does not jump
      room = into ?? null
      const on = !!s && (kind !== "near" || !!p.working),
        energy = !on || quiet ? 0 : kind === "near" ? 0.8 : p.working ? 0.55 : 0
      const asleep = kind === "open" && !!p.asleep,
        slow = 1 - Math.exp(-dt * 1.5),
        waking = time - roused < 5000
      if (slept && !asleep) roused = time
      slept = asleep
      if (was && el && el !== was.el) {
        cur.x += was.left - box.left
        cur.y += was.top - box.top
      }
      if (el) was = { el, left: box.left, top: box.top } // the page around it changed as it left: it starts from where it was seen
      const to = {
        ...cur,
        energy,
        reach: 0,
        colour: p.hue === undefined ? 0 : 1,
        join: field ? 1 : 0,
      }
      if (s)
        Object.assign(to, {
          x: s.left - box.left + s.width / 2,
          y: s.top - box.top + s.height / 2,
          oval: s.width / (s.height || 1),
          hole: s.width / 2 + (kind === "near" ? 3 : 5),
        })
      if (on)
        to.reach =
          kind === "near"
            ? 32
            : kind === "print"
              ? box.width * 0.44
              : asleep
                ? Math.min(74, box.width * 0.2)
                : Math.min(185, box.width * 0.3)
      if (s && cur.reach < 0.5 && to.reach > 0.5)
        Object.assign(cur, { x: to.x, y: to.y, hole: to.hole, oval: to.oval }) // it was out: it comes on where its owner is
      if (anew.current) {
        cur.reach = Math.min(cur.reach, 16)
        anew.current = false
      }
      Object.assign(
        to,
        kind === "near"
          ? { pitch: 3.4, thick: 1.25 }
          : kind === "print"
            ? { pitch: 3.6, thick: 1.05 }
            : { pitch: 4.4, thick: 0.86 },
      )
      const k = fresh || quiet || !pen ? 1 : 1 - Math.exp(-dt * 7),
        turn = p.hue === undefined ? 0 : ((p.hue - cur.hue + 540) % 360) - 180
      const far =
        Math.abs(to.x - cur.x) +
        Math.abs(to.y - cur.y) +
        Math.abs(to.reach - cur.reach) +
        Math.abs(turn) +
        Math.abs(to.colour - cur.colour) * 9 +
        Math.abs(to.energy - cur.energy) * 9
      for (const n of ["x", "y", "hole"] as const)
        cur[n] = mix(cur[n], to[n], k + (1 - k) * k * cur.join) // where there is a box to run to, it keeps up with the portrait
      for (const n of ["oval", "pitch", "thick", "join"] as const) cur[n] = mix(cur[n], to[n], k)
      for (const n of ["reach", "energy", "colour"] as const)
        cur[n] = mix(
          cur[n],
          to[n],
          k < 1 && (waking || (n === "colour" && kind === "open" && cur.colour < to.colour))
            ? slow
            : k,
        ) // waking takes its time, and so does the first colour
      if (p.hue !== undefined && cur.colour < 0.04) cur.hue = p.hue
      if (!field && held) {
        const q = quiet || !pen ? 1 : 1 - Math.exp(-dt * 20)
        cur.join *= 1 - q
        held = [
          mix(held[0], cur.x, q),
          mix(held[1], cur.y, q),
          mix(held[2], 8, q),
          mix(held[3], 8, q),
        ]
        if (cur.join < 0.01) {
          cur.join = 0
          held = undefined
        }
      } // the box is gone: it goes along with the light
      cur.hue = (cur.hue + turn * k + 360) % 360
      fresh = false
      if (!quiet) {
        fall += dt * cur.join * 0.034
        if (!asleep) drift += dt
      }
      // without WebGL a plain glow stands in the same place, as large as the light would be
      if (!pen)
        for (const [n, v] of [
          ["--x", cur.x],
          ["--y", cur.y],
          ["--r", kind === "print" ? 0 : cur.reach * 2.2],
        ] as const)
          c.style.setProperty(n, `${v}px`)
      // what only drifts needs few frames, what runs needs some more, what answers a hand needs them all
      if (
        fresh ||
        far > 0.6 ||
        cur.energy > 0.03 ||
        beats.current.length ||
        time - drawn > (cur.join > 0.01 ? 30 : 48) ||
        quiet
      ) {
        drawn = time
        if (tick % 15 === 0) night = isDark(getComputedStyle(c).color)
        const C = cur.colour,
          ink = night
            ? ([mix(0.86, 0.8, C), 0.13 * C, cur.hue] as const)
            : ([mix(0.42, 0.67, C), 0.15 * C, cur.hue] as const),
          wash = night
            ? ([mix(0.36, 0.5, C), 0.13 * C, cur.hue] as const)
            : ([mix(0.9, 0.88, C), 0.1 * C, cur.hue] as const)
        pen?.draw({
          ...cur,
          box: held,
          bend,
          fall,
          drift: quiet ? 4 : drift,
          beats: beats.current.map((b) => [(time - b[0]) / 1000, b[1]] as const),
          fold: kind === "near" ? 10 : kind === "print" ? 26 : mix(38, 31, cur.join),
          side: kind === "near",
          print: kind === "print",
          seed: seedOf(p.name ?? ""),
          time: quiet ? 4 : time / 1000,
          ink: kind === "print" ? (night ? [0.93, 0.01, 110] : [0.25, 0.02, 250]) : ink,
          wash,
          more: below && [
            below.left - box.left + below.width / 2,
            below.top - box.top + below.height / 2,
            below.width / 2 + 26,
            below.height / 2 + 12,
          ],
          calm: words && [
            words.left - box.left + words.width / 2,
            words.top - box.top + words.height / 2,
            Math.max(words.width * 0.75, 96),
            words.height * 0.64,
          ],
        })
      }
      tick++
      // out, printed or asked to be still: nothing more to draw until something changes
      if (pen && !(quiet || (!on && cur.reach < 0.5) || (asleep && far < 0.05 && tick > 2)))
        id = requestAnimationFrame(frame)
    }
    const go = () => {
      if (!id) {
        tick = 0
        last = performance.now()
        id = requestAnimationFrame(frame)
      }
    }
    const lost = (e: Event) => {
        e.preventDefault()
        pen = null
        plain()
        cancelAnimationFrame(id)
        id = 0
        go()
      },
      back = () => {
        pen = engrave(c)
        plain()
        go()
      }
    wake.current = go
    go()
    const size = new ResizeObserver(go),
      theme = new MutationObserver(go),
      motion = matchMedia("(prefers-reduced-motion: reduce)"),
      scheme = matchMedia("(prefers-color-scheme: dark)")
    size.observe(c)
    theme.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme", "class"],
    })
    motion.addEventListener("change", go)
    scheme.addEventListener("change", go)
    c.addEventListener("webglcontextlost", lost)
    c.addEventListener("webglcontextrestored", back)
    document.fonts?.ready.then(() => wake.current())
    return () => {
      cancelAnimationFrame(id)
      id = -1
      wake.current = () => {}
      size.disconnect()
      theme.disconnect()
      motion.removeEventListener("change", go)
      scheme.removeEventListener("change", go)
      c.removeEventListener("webglcontextlost", lost)
      c.removeEventListener("webglcontextrestored", back)
    }
  }, [])
  return (
    <canvas
      ref={canvas}
      className={cx(
        "lt-light",
        `lt-light--${props.kind ?? "open"}`,
        props.hue !== undefined && "party",
        className,
      )}
      style={{ "--lt-hue": props.hue } as CSSProperties}
      aria-hidden="true"
    />
  )
}
/** The canvas takes the page's paper as its `color`, so that it knows day from night wherever it is put. */
function isDark(colour: string) {
  const [r = 255, g = 255, b = 255] = (colour.match(/[\d.]+/g) ?? []).map(Number)
  return r * 0.3 + g * 0.6 + b * 0.1 < 128
}

export interface RuleProps {
  /** 0–359, the colour of whoever works. Leave it out for plain ink. */
  hue?: number
  /** the swellings travel along the line */
  working?: boolean
  /** 0–1, how loud: for a voice. Takes the place of the pulse. */
  level?: number
  className?: string
}
/** The same line seen from the side: a swelled rule at rest, a pulse while someone works. Decoration: write what is being done beneath it. */
export function Rule({ hue, working = false, level, className }: RuleProps) {
  const canvas = useRef<HTMLCanvasElement>(null),
    now = useRef({ working, level }),
    wake = useRef(() => {})
  now.current = { working, level }
  useEffect(() => wake.current(), [working, level, hue])
  useEffect(() => {
    const c = canvas.current!,
      g = c.getContext?.("2d")
    let id = 0,
      last = 0,
      e = 0,
      loud = 0
    if (!g) return
    const frame = (time: number) => {
      id = 0
      const p = now.current,
        live = (p.working || p.level !== undefined) && !still(),
        k = 1 - Math.exp(-Math.min(0.05, (time - last) / 1000) * 7),
        T = time / 1000
      last = time
      e = still() ? +live : mix(e, +live, k)
      loud = mix(loud, p.level ?? 1, k * 2 > 1 ? 1 : k * 2)
      const d = grain(),
        w = c.clientWidth,
        h = c.clientHeight,
        W = Math.round(w * d),
        H = Math.round(h * d)
      if (c.width !== W || c.height !== H) {
        c.width = W
        c.height = H
      }
      g.setTransform(d, 0, 0, d, 0, 0)
      g.clearRect(0, 0, w, h)
      g.beginPath()
      const half = (x: number) => {
        const u = x / (w || 1),
          beat =
            Math.max(0, Math.sin(u * 9 - T * 3.1)) ** 3 +
            0.7 * Math.max(0, Math.sin(u * 15.3 - T * 4.4 + 1)) ** 4
        return 0.35 + Math.sin(Math.PI * u) * (1.05 * (1 - e) + e * (0.5 + beat * h * 0.24 * loud))
      }
      for (let x = 0; x <= w; x += 3) g.lineTo(x, h / 2 - half(x))
      for (let x = w - (w % 3); x >= 0; x -= 3) g.lineTo(x, h / 2 + half(x))
      g.closePath()
      g.fillStyle = getComputedStyle(c).color
      g.globalAlpha = 0.4 + 0.6 * e
      g.fill()
      if (live || Math.abs(e - +live) > 0.01) id = requestAnimationFrame(frame)
    }
    const go = () => {
      if (!id) {
        last = performance.now()
        id = requestAnimationFrame(frame)
      }
    }
    wake.current = go
    const size = new ResizeObserver(go),
      theme = new MutationObserver(go)
    size.observe(c)
    theme.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme", "class"],
    })
    return () => {
      cancelAnimationFrame(id)
      id = -1
      wake.current = () => {}
      size.disconnect()
      theme.disconnect()
    }
  }, [])
  return (
    <canvas
      ref={canvas}
      className={cx("lt-rule", hue !== undefined && "party", className)}
      style={{ "--lt-hue": hue } as CSSProperties}
      aria-hidden="true"
    />
  )
}

export interface HaloProps {
  /** 0–359, the colour of whoever is at work; when nobody is, of whom the words go to. Leave it out for plain ink. */
  hue?: number
  /** someone works: the swellings run round the box and it glows */
  working?: boolean
  /** the cursor is in the box */
  lit?: boolean
  /** Gives the line one push whenever it changes, such as with the text being written. */
  stir?: unknown
  /** The portrait whose light falls on the box, where `Light` runs `into` it. The edge then swells with that light. */
  from?: Place
  className?: string
}
/** how far the glow may reach beyond the box, as in .lt-halo */
const REACH = 14
/** The same line closed round the box one writes in. The box has no border and no corner of its own: put this first in an element with the class `lt-lit`. */
export function Halo({ hue, working = false, lit = false, stir, from, className }: HaloProps) {
  const canvas = useRef<HTMLCanvasElement>(null),
    now = useRef({ working, lit, from, hue }),
    push = useRef(0),
    wake = useRef(() => {}),
    first = useRef(true)
  now.current = { working, lit, from, hue }
  useEffect(() => {
    if (!first.current) push.current = Math.min(1, push.current + 0.35)
    first.current = false
    wake.current()
  }, [stir])
  useEffect(() => wake.current(), [working, lit, hue])
  useEffect(() => {
    const c = canvas.current!,
      g = c.getContext?.("2d")
    if (!g) return
    let id = 0,
      last = 0,
      tick = 0,
      work = 0,
      near = 0,
      fed = 0,
      way = 0,
      drawn = 0,
      tint: number | undefined,
      fresh = true,
      line = "",
      sheet = "",
      night = false,
      bend = 0,
      box = { key: "", ...contour(1, 1, 0) }
    const halo = document.createElement("canvas"),
      blur = halo.getContext("2d")!
    let blurred = "" // the glow, blurred once and then only made stronger or weaker
    const frame = (time: number) => {
      id = 0
      const p = now.current,
        quiet = still(),
        dt = Math.min(0.05, (time - last) / 1000),
        k = quiet || fresh ? 1 : 1 - Math.exp(-dt * 7),
        T = quiet ? 4 : time / 1000
      last = time
      const begun = !fresh
      fresh = false
      work = mix(work, +p.working, k)
      near = mix(near, +p.lit, k)
      const s = p.from?.current?.getBoundingClientRect()
      fed = mix(fed, +!!s, k)
      if (s) way = c.getBoundingClientRect().top + REACH - s.top - s.height / 2
      if (
        begun &&
        !quiet &&
        fed > 0.01 &&
        !p.working &&
        !push.current &&
        Math.abs(near - +p.lit) < 0.01 &&
        Math.abs(fed - +!!s) < 0.01 &&
        tint === p.hue &&
        time - drawn < 30
      ) {
        id = requestAnimationFrame(frame)
        return
      }
      drawn = time
      push.current = quiet ? 0 : Math.max(0, push.current - dt * 0.7)
      const turn =
          p.hue === undefined || tint === undefined || k === 1
            ? 0
            : ((p.hue - tint + 540) % 360) - 180,
        turning = Math.abs(turn) > 0.5 // from one party's colour to the next as Light does
      tint = turning ? (tint! + turn * k + 360) % 360 : p.hue
      if (tint !== undefined) c.style.setProperty("--lt-hue", `${tint}`)
      if (tick++ % 15 === 0 || turning) {
        const style = getComputedStyle(c)
        line = style.color
        sheet = style.fill
        night = isDark(sheet)
        bend = parseFloat(style.borderTopLeftRadius) || 0
      }
      const w = c.clientWidth - REACH * 2,
        h = c.clientHeight - REACH * 2,
        d = grain(),
        W = Math.round((w + REACH * 2) * d),
        H = Math.round((h + REACH * 2) * d),
        key = `${w} ${h} ${bend}`
      if (w <= 0 || h <= 0) return
      if (c.width !== W || c.height !== H) {
        c.width = W
        c.height = H
      }
      if (box.key !== key) box = { key, ...contour(w, h, bend) }
      const { points, length } = box,
        n = points.length,
        trace = (ps: readonly (readonly number[])[], on = g) => {
          ps.forEach((q, i) => (i ? on.lineTo(q[0]!, q[1]!) : on.moveTo(q[0]!, q[1]!)))
          on.closePath()
        }
      g.setTransform(d, 0, 0, d, REACH * d, REACH * d)
      g.clearRect(-REACH, -REACH, w + REACH * 2, h + REACH * 2)
      const glow = Math.min(
        night ? 0.7 : 0.42,
        (near * 0.45 + work * 0.4 + push.current * 0.4) * (night ? 1 : 0.55),
      )
      if (glow > 0.01) {
        if (blurred !== key + line) {
          blurred = key + line
          halo.width = w + REACH * 2
          halo.height = h + REACH * 2
          blur.translate(REACH, REACH)
          blur.shadowColor = blur.fillStyle = line
          blur.shadowBlur = 10
          blur.beginPath()
          trace(points, blur)
          blur.fill()
        }
        g.globalAlpha = glow
        g.drawImage(halo, -REACH, -REACH, w + REACH * 2, h + REACH * 2)
        g.globalAlpha = 1
      }
      g.beginPath()
      trace(points)
      g.fillStyle = sheet
      g.fill()
      if (fed > 0.01) {
        // a sheet lying in the light: a little of the colour comes in over its top edge
        const tinge = g.createRadialGradient(
          w / 2,
          -way,
          Math.max(0, way),
          w / 2,
          -way,
          Math.max(0, way) + 96,
        )
        tinge.addColorStop(0, line)
        tinge.addColorStop(1, `color-mix(in srgb, ${line} .5%, transparent)`)
        g.globalAlpha = fed * (night ? 0.13 : 0.085)
        g.fillStyle = tinge
        g.fill()
        g.globalAlpha = 1
      }
      // At rest a swelled rule along the two long sides, thinnest in the bends. At work, and with every word, the swellings run round.
      const half = ([x, y, along]: Point) => {
        const flat =
            Math.min(y, h - y) < 1 ? Math.sin(Math.PI * Math.min(1, Math.max(0, x / w))) ** 1.6 : 0,
          a = (along / length) * Math.PI * 2
        const beat =
          Math.max(0, Math.sin(a * 2 - T * 1.7)) ** 6 +
          0.7 * Math.max(0, Math.sin(a * 3 - T * 2.3 + 1)) ** 8
        const u = Math.abs(x - w / 2),
          run = y < 1 ? u : y > h - 1 ? w + h - u : w / 2 + y // from the middle of the top, as light runs in engrave.ts
        return (
          0.5 +
          0.25 * near +
          flat * (0.55 + 0.45 * near) * (1 - work * 0.55) * (1 - fed * 0.7) +
          beat * (1.5 * work + 1.6 * push.current * (1 - fed)) +
          fed * (stream(way + run, T) * 1.5 + push.current * 0.45) * Math.exp(-run / 420)
        )
      }
      const side = (sign: number) =>
        points.map((q, i) => {
          const a = points[(i + n - 1) % n]!,
            b = points[(i + 1) % n]!,
            l = Math.hypot(b[0] - a[0], b[1] - a[1]) || 1,
            t = sign * half(q)
          return [q[0] + ((b[1] - a[1]) / l) * t, q[1] - ((b[0] - a[0]) / l) * t]
        })
      g.beginPath()
      trace(side(1))
      trace(side(-1).toReversed())
      g.fillStyle = line
      g.fill("evenodd")
      c.classList.add("lt-halo--drawn")
      if (
        !quiet &&
        (p.working ||
          s ||
          turning ||
          push.current > 0 ||
          Math.abs(work - +p.working) > 0.01 ||
          Math.abs(near - +p.lit) > 0.01)
      )
        id = requestAnimationFrame(frame)
    }
    const go = () => {
      tick = 0
      if (!id) {
        last = performance.now()
        id = requestAnimationFrame(frame)
      }
    }
    wake.current = go
    go()
    const size = new ResizeObserver(go),
      theme = new MutationObserver(go),
      scheme = matchMedia("(prefers-color-scheme: dark)"),
      motion = matchMedia("(prefers-reduced-motion: reduce)")
    size.observe(c)
    theme.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme", "class"],
    })
    scheme.addEventListener("change", go)
    motion.addEventListener("change", go)
    return () => {
      cancelAnimationFrame(id)
      id = -1
      wake.current = () => {}
      size.disconnect()
      theme.disconnect()
      scheme.removeEventListener("change", go)
      motion.removeEventListener("change", go)
    }
  }, [])
  return (
    <canvas
      ref={canvas}
      className={cx("lt-halo", hue !== undefined && "party", className)}
      style={{ "--lt-hue": hue } as CSSProperties}
      aria-hidden="true"
    />
  )
}
