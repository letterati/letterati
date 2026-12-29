/** A path to a directory, and what is being typed behind its last slash. */
export function split(path: string) {
  const at = path.lastIndexOf("/") + 1
  return { parent: path.slice(0, at), rest: path.slice(at) }
}

/** Whether it says by itself where it is. */
export const whole = (path: string) => /^(\/|~(\/|$))/.test(path)

/** A path as its user writes it: short where it is within their home. */
export function fromHome(path: string, user = "") {
  const home = (user === "root" ? ["/root"] : [`/home/${user}`, `/Users/${user}`]).find(
    (at) => user && `${path}/`.startsWith(`${at}/`),
  )
  return home ? `~${path.slice(home.length)}` : path
}

/** The last part of a path. */
export const last = (path: string) => split(path.replace(/\/+$/, "")).rest || path

/** A long path by its end, which tells more than how it begins. */
export function short(path: string, longest = 36) {
  const parts = path.split("/")
  while (parts.length > 1 && parts.join("/").length + 2 > longest) parts.shift()
  const end = parts.join("/")
  return path.length > longest ? `…/${end}` : path
}

/** A path as seen from a directory: short when it is within. */
export const within = (directory: string, path: string) => {
  const from = directory.endsWith("/") ? directory : `${directory}/`
  return path.startsWith(from) && path.length > from.length ? path.slice(from.length) : path
}
