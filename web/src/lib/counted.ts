/** A number of something out of an address, where there may be anything. */
export const counted = (of: unknown) =>
  Number.isSafeInteger(of) && Number(of) > 0 ? Number(of) : undefined
