const two = (value: number): string => String(value).padStart(2, '0');

/** When something was last so, as a person says it: "today 18:04", "yesterday 18:04", else the day. */
export function asOfWords(at: string | undefined, now: Date): string | undefined {
  const then = new Date(at ?? '');
  if (Number.isNaN(then.getTime())) {
    return undefined;
  }

  const clock = `${two(then.getHours())}:${two(then.getMinutes())}`;
  const daysAgo = (days: number): boolean =>
    new Date(now.getFullYear(), now.getMonth(), now.getDate() - days).toDateString() ===
    then.toDateString();
  return daysAgo(0)
    ? `today ${clock}`
    : daysAgo(1)
      ? `yesterday ${clock}`
      : `${String(then.getFullYear())}-${two(then.getMonth() + 1)}-${two(then.getDate())}`;
}
