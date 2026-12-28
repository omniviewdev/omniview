// The choice of a picker that takes several values (SC1). Framework-free: the picker reports the WHOLE new list after each press, and an empty list means every value, never a choice of none.

/** The whole choice after a press on one id: it is taken away when it is chosen, and added after the others when it is not. The list that was handed in is not changed. */
export function toggled(chosen: readonly string[], id: string): readonly string[] {
  return chosen.includes(id) ? chosen.filter((one) => one !== id) : [...chosen, id];
}

/**
 * The value a query offers to be chosen as, for a picker that takes a typed value: what was typed, without the white space round it, when it is not empty and is no option's label (whole and exactly) and is not chosen already.
 * Otherwise nothing is offered.
 */
export function offered(
  query: string,
  options: ReadonlyArray<{ readonly label: string }>,
  chosen: readonly string[],
): string | undefined {
  const typed = query.trim();
  return typed === '' || chosen.includes(typed) || options.some((option) => option.label === typed)
    ? undefined
    : typed;
}
