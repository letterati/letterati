import { listen } from "./core"
import { shared } from "./preference"

/** Whether this browser makes a sound when there is something new. */
const wanted = shared("letterati.sound", (kept) => kept !== "false")
export const useSound = wanted.use
export const setSound = (on: boolean) => wanted.change(() => on)

/** It sleeps but for the moments it is heard: one that runs keeps some machines
 * from going to sleep. */
let audio: AudioContext | undefined
let allowed = false
let playing = 0

/** Whether the page is to make sounds, and the browser lets it. */
export const canSound = () => allowed && wanted.get()

/** Browsers let a page make a sound only once somebody pressed something there.
 * To be called while that happens. */
export function allowSound() {
  if (allowed || !wanted.get()) return
  try {
    audio ??= new AudioContext()
    void audio.resume().then(() => {
      allowed = true
      rest()
    })
  } catch {
    // There is nothing to hear it with.
  }
}

function rest() {
  if (playing === 0) void audio?.suspend()
}

/** Two soft notes, one above the other. */
const notes = [
  { pitch: 587.33, at: 0 },
  { pitch: 880, at: 0.13 },
]
const loudness = 0.07
const fades = 0.5

/** Makes the sound. Where it may not, nothing happens. */
export async function chime() {
  playing++
  try {
    audio ??= new AudioContext()
    const asked = Date.now()
    await audio.resume()
    // It may have waited until somebody pressed something, and is old by then.
    if (Date.now() - asked > 1000) return
    const start = audio.currentTime + 0.02
    const ended = notes.map(({ pitch, at }) => {
      const tone = new OscillatorNode(audio!, { frequency: pitch })
      const volume = new GainNode(audio!, { gain: 0 })
      volume.gain.setValueAtTime(0, start + at)
      volume.gain.linearRampToValueAtTime(loudness, start + at + 0.01)
      volume.gain.exponentialRampToValueAtTime(0.0001, start + at + fades)
      tone.connect(volume).connect(audio!.destination)
      tone.start(start + at)
      tone.stop(start + at + fades)
      return new Promise((done) => tone.addEventListener("ended", done))
    })
    await Promise.all(ended)
  } catch {
    // It is a sound, and not worth a word.
  } finally {
    playing--
    rest()
  }
}

// The core asks one page, though several are open.
listen(({ sound }) => {
  if (sound && wanted.get()) void chime()
})
