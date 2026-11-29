// What the screen's chord for the accessible scrollback view opens (`useAccessibleView.tsx`). The body makes the session before its screen, because the screen's own key handler has to call it, and the hook that draws the view
// binds it once the screen is there, as the find bar's session is (`find/findSession.ts`).

export type ReaderSession = {
  /** Opens the view the hook bound, and does nothing while none is bound. */
  readonly open: () => void;
  /** Binds the way to open it; returns what unbinds it (only if it is still the one bound). */
  readonly bind: (open: () => void) => () => void;
};

export function createReaderSession(): ReaderSession {
  let bound: (() => void) | undefined;
  return {
    open: () => {
      bound?.();
    },
    bind: (open) => {
      bound = open;
      return () => {
        if (bound === open) {
          bound = undefined;
        }
      };
    },
  };
}
