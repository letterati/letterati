import { address } from "./files"
import type { Person } from "./mention"

/** How somebody is shown in a `Seal`: with their avatar, or else with their mark or the
 * first letter of their name. */
export const portraitOf = ({
  name,
  hue,
  mark,
  avatarFileId,
}: Pick<Person, "name" | "hue" | "mark" | "avatarFileId">) => ({
  name,
  hue,
  mark,
  src: avatarFileId ? address({ id: avatarFileId }) : undefined,
})
