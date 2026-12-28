/** Why the Refresh command cannot be used now: the word written where the person reads the page (ch14 P2), or nothing. `word`: what the page says of the wait in the place of `Loading`. */
export function refreshReason(
  busy: boolean,
  loading: boolean,
  word = 'Loading',
): string | undefined {
  if (busy) {
    return 'Refreshing';
  }

  return loading ? word : undefined;
}
