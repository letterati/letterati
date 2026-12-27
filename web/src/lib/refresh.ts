import { listen } from "./core"
import { queries } from "./models"

/** Asks again for what begins with a key, whenever that may have changed. The core
 * answers whenever anything is not as it was, sometimes many times in a second. Only a
 * page that shows some of this asks again. It returns how to have it done at once. */
export function refreshing(queryKey: string[]) {
  const refresh = () => queries.invalidateQueries({ queryKey })
  let soon: ReturnType<typeof setTimeout> | undefined
  listen(() => {
    soon ??= setTimeout(() => {
      soon = undefined
      void refresh()
    }, 100)
  })
  return refresh
}
