import { shared } from "./preference"

/** Whether this browser makes a sound when an agent sent a message, and when a coding
 * agent is done or needs the user. */
const off = (key: string) => shared(key, (kept) => kept === "true")
const wanted = {
  messages: off("letterati.sound.messages"),
  codingAgents: off("letterati.sound.coding-agents"),
}
export type Heard = keyof typeof wanted
export const useSound = (of: Heard) => wanted[of].use()
export const setSound = (of: Heard, on: boolean) => wanted[of].change(() => on)

/** It sleeps but for the moments it is heard: one that runs keeps some machines
 * from going to sleep. */
let audio: AudioContext | undefined
let allowed = false
let playing = 0

/** Whether the page is to make these sounds, and the browser lets it. */
export const canSound = (of: Heard) => allowed && wanted[of].get()

/** Browsers let a page make a sound only once somebody pressed something there.
 * To be called while that happens. */
export function allowSound() {
  if (allowed || !Object.values(wanted).some((one) => one.get())) return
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

/** Soft notes: a message goes up by two, what is done by three, and what needs the
 * user goes down and comes back. */
const sounds = {
  message: [
    { pitch: 587.33, at: 0 },
    { pitch: 880, at: 0.13 },
  ],
  done: [
    { pitch: 523.25, at: 0 },
    { pitch: 659.26, at: 0.12 },
    { pitch: 783.99, at: 0.24 },
  ],
  needsUser: [
    { pitch: 987.77, at: 0 },
    { pitch: 739.99, at: 0.16 },
    { pitch: 987.77, at: 0.32 },
  ],
}
const loudness = 0.07
const fades = 0.5

/** Makes a sound. Where it may not, nothing happens. */
export async function play(sound: keyof typeof sounds) {
  playing++
  try {
    audio ??= new AudioContext()
    const asked = Date.now()
    await audio.resume()
    allowed = true
    // It may have waited until somebody pressed something, and is old by then.
    if (Date.now() - asked > 1000) return
    const start = audio.currentTime + 0.02
    const ended = sounds[sound].map(({ pitch, at }) => {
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
