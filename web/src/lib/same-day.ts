/** Whether two moments are on one day, where the user is. */
export const sameDay = (a: number, b: number) =>
  new Date(a).toDateString() === new Date(b).toDateString()
