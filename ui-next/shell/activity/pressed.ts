/** The notifications of the system, of which a person pressed one. */
export type PressedRuns = {
  /** What this window is to open. The host answers it once, and an empty run is the list. */
  readonly take: () => Promise<{ readonly open: boolean; readonly run?: string | undefined }>;
  /** Hears that some window has something to open. */
  readonly subscribe: (listener: () => void) => () => void;
};

/** Opens what a person pressed: also what was pressed before this window was there. */
export function followPresses(
  { take, subscribe }: PressedRuns,
  open: (run: string | undefined) => void,
): () => void {
  const ask = () => {
    take().then(
      (pressed) => {
        // Also after the end: the host does not say it again.
        if (pressed.open) {
          open(pressed.run === '' ? undefined : pressed.run);
        }
      },
      (error: unknown) => {
        console.warn('The host did not say which run was pressed', error);
      },
    );
  };

  const stop = subscribe(ask);
  ask();
  return stop;
}
