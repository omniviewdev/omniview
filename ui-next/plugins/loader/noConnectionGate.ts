/** Whether the page of `pluginID` that the window shows declares that it is read in no connection (`scope: 'plugin'` in its registration). */
export type NoConnectionGate = (pluginID: string) => boolean;

let gate: NoConnectionGate | undefined;

/** The window gives the gate while it shows pages, and the function it returns takes it back. Without one no call is made without a connection. */
export function provideNoConnectionGate(next: NoConnectionGate): () => void {
  gate = next;
  return () => {
    if (gate === next) {
      gate = undefined;
    }
  };
}

/**
 * Whether a page's call may go: one that names a connection always may, and one that says the empty connection only from a page that declares it is read in none. A page of a connection that lost its connection is refused so, whatever it says of itself.
 * The pages of one plugin share one runtime, so what is held is the page on screen.
 */
export const mayGoWithout = (pluginID: string, connection: unknown): boolean =>
  connection !== '' || gate?.(pluginID) === true;
