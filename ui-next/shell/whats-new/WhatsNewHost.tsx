import { useEffect, useRef, useSyncExternalStore } from 'react';
import type { NoticesStore } from '../../shell';
import { hostModalOpen } from '../consent/ConsentPrompt';
import type { Updates } from '../updates/store';
import { keepSeenIn, type SeenSlot } from './seen';
import { platformHere } from './words';

export type WhatsNewHostProps = {
  readonly updates: Updates;
  readonly notices: NoticesStore;
  /** This computer has run Omniview before: a window's session was saved. Undefined: it could not be read. */
  readonly hasRunBefore: boolean | undefined;
  /** Where the host keeps what was told. Absent: nothing outlives the window. */
  readonly slot?: SeenSlot | undefined;
  /** It ran the interface before 0.37.0, which saved no session of this kind. */
  readonly ranOldInterface?: (() => Promise<boolean>) | undefined;
  readonly open: () => boolean;
};

/**
 * Whether what has the keyboard would be missed: a terminal, or a field that holds something. An empty field that the page focused itself (the search of a long list), in a window that nobody has
 * touched, is nothing that a tab takes away.
 */
function isHeld(at: Element | null): boolean {
  if (at === null) {
    return false;
  }

  if (at.matches('.xterm-helper-textarea, select')) {
    return true;
  }

  if (at instanceof HTMLInputElement || at instanceof HTMLTextAreaElement) {
    return at.value !== '';
  }

  return (
    at.matches('[contenteditable]:not([contenteditable="false"])') && (at.textContent ?? '') !== ''
  );
}

const no = async (): Promise<boolean> => false;

/** Tells once of the update that brought the running version, in the main window and after its first frame. */
export function WhatsNewHost({
  updates,
  notices,
  hasRunBefore,
  slot,
  ranOldInterface = no,
  open,
}: WhatsNewHostProps) {
  // Every window reads and writes the record; this effect stands before the one that tells.
  useEffect(() => {
    keepSeenIn(slot);
  }, [slot]);
  // The version can come long after the window did, so what a person does is listened for from its first frame.
  const touched = useRef(false);
  useEffect(() => {
    const touch = (): void => {
      touched.current = true;
    };
    // Somebody who only reads scrolls.
    const events = ['keydown', 'pointerdown', 'wheel', 'compositionstart'] as const;
    for (const event of events) {
      window.addEventListener(event, touch, { capture: true, passive: true });
    }

    return () => {
      for (const event of events) {
        window.removeEventListener(event, touch, true);
      }
    };
  }, []);
  const { main, status } = useSyncExternalStore(updates.subscribe, updates.getSnapshot);
  const version = main === true ? status?.version : undefined;
  const told = useRef(false);
  useEffect(() => {
    if (version === undefined || version === '' || told.current) {
      return;
    }

    told.current = true;
    void (async () => {
      const [{ tellArrival }, { readNewsSetting }] = await Promise.all([
        import('./arrival'),
        import('./setting'),
      ]);
      const tell = async (): Promise<void> =>
        tellArrival({
          version,
          hasRunBefore,
          // A tab that opens takes the window: not from a person who has typed, pressed or scrolled, has a dialog or the palette open, or is in a terminal or a field with text. Asked as it opens.
          untouched: () => !touched.current && !hostModalOpen() && !isHeld(document.activeElement),
          ranOldInterface,
          releases: async () => (await import('virtual:releases')).releases,
          setting: readNewsSetting,
          platform: platformHere(),
          notices,
          open,
        });
      // Two pages of one browser can start at once: the second finds it told. A page that is closed on the way lets the next one in.
      // A web view can have the locks and refuse them to its page: the update is told all the same.
      let isStarted = false;
      const start = async (): Promise<void> => {
        isStarted = true;
        await tell();
      };
      if (!('locks' in navigator)) {
        await start();
        return;
      }

      await navigator.locks.request('ov.whats-new', start).catch(async (error: unknown) => {
        if (isStarted) {
          throw error;
        }

        await start();
      });
    })().catch((error: unknown) => {
      console.warn('[whats-new] the update could not be told', error);
    });
  }, [version, hasRunBefore, ranOldInterface, notices, open]);
  return null;
}
