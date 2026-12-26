import { useChordRoute } from './router';

/**
 * The chord of `host.app.quit` (Control Q, Control Shift Q) quits where there is no application menu to do it. A terminal that has the focus keeps Control Q, which is XON there (`router.ts`): the menu's
 * Control Shift Q quits from there.
 */
export function useQuitChord(quit: (() => void) | undefined): void {
  useChordRoute('quit', (event, { keymap }) => {
    if (keymap.route('quit', event) === undefined) {
      return;
    }

    event.preventDefault();
    if (!event.repeat) {
      quit?.();
    }
  }, { enabled: quit !== undefined });
}
