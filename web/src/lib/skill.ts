/** What a SKILL.md says below the lines about itself, which the page shows as the
 * description. As the core reads it: they stand between two lines of three dashes. A
 * text that has no such lines, or is cut off within them, stays as it is. */
export const body = (text: string) =>
  text.replace(/^\uFEFF?---[ \t]*\r?\n(?:[^\n]*\n)*?---[ \t]*(?:\r?\n|$)/, "").trim()
