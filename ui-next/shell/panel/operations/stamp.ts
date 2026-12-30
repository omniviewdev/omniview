/** The tip of a start: the date and the time with its seconds, in the machine's own time and language. A time that is not a time has none. */
export function stampOf(at: number): string {
  const instant = new Date(at);
  return Number.isNaN(instant.getTime())
    ? ''
    : instant.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
}
