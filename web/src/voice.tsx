import { cn } from "cn"
import { Download, Pause, Play } from "lucide-react"
import { type CSSProperties, useRef, useState } from "react"

import { address, type Kept } from "@/lib/files"
import { clock } from "@/lib/speech"
import { m } from "@/paraglide/messages"
import { Button, buttonVariants } from "@/ui/button"

/** Why there are no words below it. Which service it was, and what that said, is
 * the agent's to tell. */
const why: Record<string, () => string> = {
  silent: m.voice_silent,
  long: m.voice_long,
  not_connected: m.voice_nobody,
}

/** Nothing is missing below it: the words are there that were heard, or that an agent said. */
const whole = new Set(["heard", "said"])

const press = "max-md:size-11 pointer-coarse:size-11"

/** A voice message, to hear it again. What was said in it stands below, as the
 * message's words. */
export function Voice({ file }: { file: Kept }) {
  const audio = useRef<HTMLAudioElement>(null)
  const [playing, setPlaying] = useState(false)
  const [at, setAt] = useState(0)
  const [length, setLength] = useState(0)
  const [broken, setBroken] = useState(false)
  const { voice = "" } = file

  async function play() {
    // One at a time.
    for (const other of document.querySelectorAll("audio")) other.pause()
    try {
      await audio.current!.play()
    } catch {
      // It was paused before it began, or cannot be played, which onError tells.
    }
  }

  return (
    <div className={cn("grid gap-1", whole.has(voice) && "pb-1")}>
      <fieldset aria-label={m.voice_label()} className="w-80 max-w-full min-w-0">
        {/* Browsers do not set what is in a fieldset in the middle of it. */}
        <div className="flex min-h-11 items-center gap-1.5 border px-1.5">
          {/* oxlint-disable-next-line jsx-a11y/media-has-caption -- the words stand below */}
          <audio
            ref={audio}
            src={address(file, "?play")}
            preload="metadata"
            onPlay={() => setPlaying(true)}
            onPause={() => setPlaying(false)}
            onEnded={() => setAt(0)}
            onTimeUpdate={({ currentTarget: { currentTime, ended } }) =>
              !ended && setAt(currentTime)
            }
            onDurationChange={({ currentTarget: { duration } }) =>
              setLength(Number.isFinite(duration) ? duration : 0)
            }
            onError={() => setBroken(true)}
          />
          {broken ? (
            <span className="caption min-w-0 flex-1 px-1.5 text-muted-foreground">
              {m.voice_broken()}
            </span>
          ) : (
            <>
              <Button
                variant="ghost"
                size="icon"
                aria-label={playing ? m.voice_pause() : m.voice_play()}
                className={press}
                onClick={() => (playing ? audio.current!.pause() : void play())}
              >
                {playing ? <Pause /> : <Play />}
              </Button>
              <input
                type="range"
                aria-label={m.voice_place()}
                aria-valuetext={clock(at)}
                min={0}
                max={length || 1}
                step={0.1}
                value={at}
                disabled={!length}
                // How much of it is over is in the line itself, which not every browser fills.
                style={{ "--over": `${(at / (length || 1)) * 100}%` } as CSSProperties}
                className={cn(
                  "h-8 min-w-0 flex-1 cursor-pointer appearance-none pointer-coarse:h-11",
                  "bg-[linear-gradient(to_right,var(--primary)_var(--over),var(--input)_var(--over))] bg-size-[100%_2px] bg-center bg-no-repeat",
                  "[&::-webkit-slider-thumb]:size-3 [&::-webkit-slider-thumb]:appearance-none [&::-webkit-slider-thumb]:rounded-full [&::-webkit-slider-thumb]:bg-primary",
                  "[&::-moz-range-thumb]:size-3 [&::-moz-range-thumb]:rounded-full [&::-moz-range-thumb]:border-0 [&::-moz-range-thumb]:bg-primary",
                )}
                onChange={({ target }) => {
                  audio.current!.currentTime = Number(target.value)
                  setAt(Number(target.value))
                }}
              />
              <span className="caption px-1 text-muted-foreground tabular-nums">
                {clock(at)}
                {length > 0 && ` / ${clock(Math.max(length, 1))}`}
              </span>
            </>
          )}
          <a
            href={address(file, "?download")}
            download
            aria-label={m.files_download({ name: file.name })}
            className={cn(buttonVariants({ variant: "ghost", size: "icon" }), press)}
          >
            <Download />
          </a>
        </div>
      </fieldset>
      {!whole.has(voice) && (
        <p className="remark text-muted-foreground">{(why[voice] ?? m.voice_failed)()}</p>
      )}
    </div>
  )
}
