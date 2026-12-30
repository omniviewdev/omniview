/** What an automatic update waits for, or nothing for one that does not wait. */
export function waitedFor({
  waitsFor,
  waitsForTabs,
  waitsForOthers,
}: {
  readonly waitsFor: number;
  readonly waitsForTabs: number;
  readonly waitsForOthers: string;
}): string {
  const kinds = [
    waitsFor === 0 ? '' : `${waitsFor} ${waitsFor === 1 ? 'activity' : 'activities'}`,
    ...waitsForOthers.split(', '),
    // The host counts what is unsaved, tabs and forms on no tab alike.
    waitsForTabs === 0
      ? ''
      : `unsaved changes in ${waitsForTabs} ${waitsForTabs === 1 ? 'place' : 'places'}`,
  ].filter(Boolean);
  return [kinds.slice(0, -1).join(', '), ...kinds.slice(-1)].filter(Boolean).join(' and ');
}
