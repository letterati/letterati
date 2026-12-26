import { Rule } from "@letterati/react"
import { cn } from "cn"
import { Mic, RotateCw, Square, X } from "lucide-react"
import { useEffect, useRef, useState } from "react"

import { isConnected, listOf, useModels } from "@/lib/models"
import { clock, hear, refused, silent, type Unheard, unheard } from "@/lib/speech"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

/** The longest there is, after which it finishes by itself. */
const longest = 5 * 60_000
/** Enough for a voice: the longest one then has little more than a megabyte. */
const bits = 32_000
/** What the services take, the smallest first. A browser has one of them. */
const kinds = ["audio/webm;codecs=opus", "audio/ogg;codecs=opus", "audio/mp4"]

type Now =
  | { at: "asking" | "writing" }
  | { at: "recording"; since: number; stream: MediaStream; finish(): void }
  | { at: "failed"; why: Unheard; again?(): void }

const label = {
  asking: () => "",
  recording: m.speak_recording,
  writing: m.speak_writing,
  failed: () => "",
}

/** What the user says aloud, until `say` gets the words. The recording is in this
 * page alone, and is gone with the box, or once there are words. */
export function useSpeaking(draft: string, around: string[], say: (words: string) => void) {
  const [now, setNow] = useState<Now>()
  const latest = useRef({ around, say })
  useEffect(() => {
    latest.current = { around, say }
  })
  /** Ends whatever goes on. */
  const run = useRef<AbortController>(undefined)
  useEffect(
    () => () => {
      run.current?.abort()
      setNow(undefined)
    },
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- what was said for one conversation is not for the next
    [draft],
  )

  function begin() {
    run.current?.abort()
    run.current = new AbortController()
    return run.current.signal
  }

  async function write(recording: Blob) {
    const ended = begin()
    setNow({ at: "writing" })
    const failed = (why: Unheard) =>
      setNow({ at: "failed", why, again: why.again ? () => void write(recording) : undefined })
    try {
      const words = await hear(recording, latest.current.around, ended)
      if (ended.aborted) return
      if (!words) return failed(silent())
      setNow(undefined)
      latest.current.say(words)
    } catch (error) {
      if (!ended.aborted) failed(unheard(error))
    }
  }

  async function record() {
    const ended = begin()
    // Browsers have none on a page that somebody on the way could have changed.
    if (!window.isSecureContext)
      return setNow({ at: "failed", why: { text: m.speak_insecure(), again: false } })
    setNow({ at: "asking" })
    let stream: MediaStream | undefined
    // The browser shows that it records for as long as this is not done.
    const release = () => stream?.getTracks().forEach((track) => track.stop())
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true })
      if (ended.aborted) return release()
      const recorder = new MediaRecorder(stream, {
        mimeType: kinds.find((kind) => MediaRecorder.isTypeSupported(kind)),
        audioBitsPerSecond: bits,
      })
      const parts: Blob[] = []
      const finish = () => recorder.state !== "inactive" && recorder.stop()
      const timer = setTimeout(finish, longest)
      recorder.addEventListener("dataavailable", ({ data }) => parts.push(data))
      // It also stops by itself, such as when the microphone is pulled out.
      recorder.addEventListener("stop", () => {
        clearTimeout(timer)
        release()
        if (!ended.aborted) void write(new Blob(parts, { type: recorder.mimeType }))
      })
      ended.addEventListener("abort", finish)
      recorder.start()
      setNow({ at: "recording", since: Date.now(), stream, finish })
    } catch (error) {
      release()
      if (!ended.aborted) setNow({ at: "failed", why: refused(error) })
    }
  }

  return {
    now,
    record,
    drop() {
      run.current?.abort()
      setNow(undefined)
    },
  }
}

type Speaking = ReturnType<typeof useSpeaking>

const press = "max-md:size-11 pointer-coarse:size-11"

/** The button that starts it, and then finishes it. There is none while no service
 * turns recordings into words. */
export function Microphone({ of: { now, record } }: { of: Speaking }) {
  const { data } = useModels()
  if (!now && !listOf(data, "hearing").some((of) => isConnected(of, data!))) return null
  const recording = now?.at === "recording"
  return (
    <>
      {/* For those who do not see it. It is there before there is anything to say, or
      else it would not be heard. */}
      <output className="sr-only">{now && label[now.at]()}</output>
      <Button
        variant={recording ? "default" : "ghost"}
        size="icon"
        aria-label={recording ? m.speak_finish() : m.speak_start()}
        className={press}
        disabled={now?.at === "asking" || now?.at === "writing"}
        focusableWhenDisabled
        onClick={() => (recording ? now.finish() : void record())}
      >
        {recording ? <Square className="fill-current" /> : <Mic />}
      </Button>
    </>
  )
}

/** What goes on, over the words. */
export function Recorded({ of: { now, drop }, back }: { of: Speaking; back(): void }) {
  if (!now || now.at === "asking") return null
  const { why, again } = now.at === "failed" ? now : {}
  return (
    <div className="ui mb-2 flex min-h-8 items-center gap-3">
      {why ? (
        <p role="alert" className="min-w-0 flex-1 text-stuck">
          {why.text}
          {why.detail && <span className="caption block wrap-anywhere">{why.detail}</span>}
        </p>
      ) : (
        <span aria-hidden className={cn("text-muted-foreground", now.at === "writing" && "flex-1")}>
          {label[now.at]()}
        </span>
      )}
      {now.at === "recording" && (
        <>
          <Loudness stream={now.stream} />
          <Running since={now.since} />
        </>
      )}
      <span className="flex shrink-0 items-center">
        {again && (
          <Button
            variant="ghost"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => {
              again()
              back()
            }}
          >
            <RotateCw />
            {m.speak_again()}
          </Button>
        )}
        <Button
          variant="ghost"
          size="icon"
          aria-label={m.speak_drop()}
          className={press}
          onClick={() => {
            drop()
            back()
          }}
        >
          <X />
        </Button>
      </span>
    </div>
  )
}

function Running({ since }: { since: number }) {
  const [now, setNow] = useState(since)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 250)
    return () => clearInterval(timer)
  }, [])
  return (
    <span role="timer" className="text-muted-foreground tabular-nums">
      {clock((now - since) / 1000)}
    </span>
  )
}

/** The line that moves with the voice, so that one sees the microphone hears. */
function Loudness({ stream }: { stream: MediaStream }) {
  const [level, setLevel] = useState(0)
  useEffect(() => {
    const context = new AudioContext()
    const ear = context.createAnalyser()
    context.createMediaStreamSource(stream).connect(ear)
    const wave = new Float32Array(ear.fftSize)
    const timer = setInterval(() => {
      ear.getFloatTimeDomainData(wave)
      const loud = Math.sqrt(wave.reduce((sum, x) => sum + x * x, 0) / wave.length)
      // Speech seldom gets past a quarter of what there could be.
      setLevel(Math.min(1, loud * 4))
    }, 100)
    return () => {
      clearInterval(timer)
      void context.close()
    }
  }, [stream])
  return <Rule level={level} className="min-w-0 flex-1" />
}
