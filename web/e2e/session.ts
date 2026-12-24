import { execFileSync } from "node:child_process"

/** Where the login tests leave their session. */
export const session = "test-results/session.json"

/** Asks the core for a code the way its owner does. */
export const loginCode = () =>
  execFileSync(
    "../bin/letterati",
    [
      "login-code",
      "-database-url",
      process.env.LETTERATI_E2E_DATABASE_URL!,
      "-storage-url",
      process.env.LETTERATI_E2E_STORAGE_URL!,
    ],
    { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] },
  ).trim()
