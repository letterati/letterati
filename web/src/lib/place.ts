/** Where a machine is, as one writes it for ssh; the usual port goes without
 * saying. */
export function address({ user, host, port }: { user: string; host: string; port: number }) {
  if (port === 22) return `${user}@${host}`
  return `${user}@${host.includes(":") ? `[${host}]` : host}:${port}`
}

const units = ["megabyte", "gigabyte", "terabyte"]

/** The size of a disk, in the units it is sold in. */
export function size(bytes: bigint, locale: string) {
  let n = Number(bytes) / 1e6
  let unit = 0
  for (; n >= 1000 && unit < units.length - 1; unit++) n /= 1000
  return n.toLocaleString(locale, {
    style: "unit",
    unit: units[unit],
    maximumFractionDigits: n < 10 ? 1 : 0,
  })
}
