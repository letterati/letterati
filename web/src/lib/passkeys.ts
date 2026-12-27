import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import {
  AuthService,
  type PasskeyAnswer,
  type PasskeyChallenge,
  PasskeyService,
} from "@rpc/letterati/v1/auth_pb"

import { loggedIn, transport } from "./core"
import { queries } from "./models"

const auth = createClient(AuthService, transport)
export const api = createClient(PasskeyService, transport)

/** As the core counts it. */
export const longestName = 64

/** Whether this browser has them here at all. It has none over plain HTTP. */
export const supported = typeof PublicKeyCredential === "function"

/** Whether one can log in here with a passkey. Nothing until that is known; when it
 * cannot be learnt there is still the code. */
export function useLoginByPasskey() {
  const { data, isPending } = useQuery({
    queryKey: ["login-options"],
    queryFn: ({ signal }) => auth.getLoginOptions({}, { signal }),
    enabled: supported,
    retry: false,
  })
  return supported && isPending ? undefined : (data?.passkey ?? false)
}

export async function logIn() {
  const { challenge } = await auth.beginPasskeyLogin({})
  await auth.finishPasskeyLogin({ answer: await sign(challenge!) })
  loggedIn()
}

const queryKey = ["passkeys"]
export const usePasskeys = () =>
  useQuery({ queryKey, queryFn: ({ signal }) => api.listPasskeys({}, { signal }) })
export const refresh = () => queries.invalidateQueries({ queryKey })

export async function add() {
  const { challenge } = await api.beginPasskey({})
  await api.finishPasskey({ answer: await create(challenge!), fallbackName: browser() })
}

/** Proves that this is still the user, with one of the passkeys. */
export async function prove() {
  const { challenge } = await api.beginProof({})
  await api.finishProof({ answer: await sign(challenge!) })
}

/** Whether it has to be proved first that this is still the user. */
export const needsProof = (error: unknown) =>
  error instanceof ConnectError && error.code === Code.FailedPrecondition

/** What went wrong with a passkey, in the browser or in the core. */
export function explain(error: unknown) {
  if (error instanceof DOMException) {
    // For being cancelled, for taking too long and for having none there is one name.
    if (error.name === "NotAllowedError" || error.name === "AbortError")
      return m.passkey_cancelled()
    if (error.name === "InvalidStateError") return m.passkey_exists()
    return m.passkey_browser({ name: error.name })
  }
  switch (ConnectError.from(error).code) {
    case Code.InvalidArgument:
      return m.passkey_refused()
    case Code.AlreadyExists:
      return m.passkey_exists()
    case Code.ResourceExhausted:
      return m.passkey_too_many()
    default:
      return m.models_failed()
  }
}

type Answer = Pick<PasskeyAnswer, "challengeId" | "credentialJson">
type Named = Omit<PublicKeyCredentialDescriptor, "id"> & { id: string }

// The core's options and what it is answered have their bytes in base64url. Browsers can
// turn both into each other by themselves only since 2025.

async function create({ id, optionsJson }: PasskeyChallenge): Promise<Answer> {
  const options = JSON.parse(optionsJson) as Omit<
    PublicKeyCredentialCreationOptions,
    "challenge" | "user" | "excludeCredentials"
  > & {
    challenge: string
    user: { id: string; name: string; displayName: string }
    excludeCredentials?: Named[]
  }
  const made = (await navigator.credentials.create({
    publicKey: {
      ...options,
      challenge: bytes(options.challenge),
      user: { ...options.user, id: bytes(options.user.id) },
      excludeCredentials: options.excludeCredentials?.map((c) => ({ ...c, id: bytes(c.id) })),
    },
  })) as PublicKeyCredential
  const response = made.response as AuthenticatorAttestationResponse
  return answer(id, made, {
    attestationObject: text(response.attestationObject),
    transports: response.getTransports?.() ?? [],
  })
}

/** Has one of the browser's passkeys sign. It offers those there are for this host. */
async function sign({ id, optionsJson }: PasskeyChallenge): Promise<Answer> {
  const options = JSON.parse(optionsJson) as Omit<
    PublicKeyCredentialRequestOptions,
    "challenge" | "allowCredentials"
  > & { challenge: string }
  const used = (await navigator.credentials.get({
    publicKey: { ...options, challenge: bytes(options.challenge) },
  })) as PublicKeyCredential
  const response = used.response as AuthenticatorAssertionResponse
  return answer(id, used, {
    authenticatorData: text(response.authenticatorData),
    signature: text(response.signature),
    userHandle: response.userHandle ? text(response.userHandle) : "",
  })
}

const answer = (
  challengeId: string,
  credential: PublicKeyCredential,
  response: Record<string, unknown>,
): Answer => ({
  challengeId,
  credentialJson: JSON.stringify({
    id: credential.id,
    rawId: text(credential.rawId),
    type: credential.type,
    authenticatorAttachment: credential.authenticatorAttachment ?? undefined,
    clientExtensionResults: credential.getClientExtensionResults(),
    response: { clientDataJSON: text(credential.response.clientDataJSON), ...response },
  }),
})

const bytes = (value: string) =>
  Uint8Array.from(atob(value.replaceAll("-", "+").replaceAll("_", "/")), (c) => c.codePointAt(0)!)

const text = (value: ArrayBuffer) =>
  btoa(Array.from(new Uint8Array(value), (b) => String.fromCodePoint(b)).join(""))
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replace(/=+$/, "")

/** What to call a passkey when nobody knows what keeps it. */
function browser() {
  const { userAgent, maxTouchPoints } = navigator
  const first = (names: [string, RegExp][]) => names.find(([, is]) => is.test(userAgent))?.[0]
  const system = first([
    ["iOS", /iPhone|iPad/],
    ["Android", /Android/],
    // An iPad calls itself a Mac, which has no screen to touch.
    [maxTouchPoints > 1 ? "iPadOS" : "macOS", /Macintosh/],
    ["Windows", /Windows/],
    ["Linux", /Linux/],
  ])
  const program = first([
    ["Edge", /Edg/],
    ["Firefox", /Firefox|FxiOS/],
    ["Chrome", /Chrome|CriOS/],
    ["Safari", /Safari/],
  ])
  return [system, program].filter(Boolean).join(" · ")
}
