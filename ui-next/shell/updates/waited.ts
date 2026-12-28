/** What an automatic update waits for, or nothing for one that does not wait. */
export function waitedFor({
  waitsFor,
  waitsForTabs,
}: {
  readonly waitsFor: number;
  readonly waitsForTabs: number;
}): string {
  return [
    waitsFor === 0 ? '' : `${waitsFor} ${waitsFor === 1 ? 'activity' : 'activities'}`,
    // The host counts what is unsaved, tabs and forms on no tab alike.
    waitsForTabs === 0
      ? ''
      : `unsaved changes in ${waitsForTabs} ${waitsForTabs === 1 ? 'place' : 'places'}`,
  ]
    .filter(Boolean)
    .join(' and ');
}
