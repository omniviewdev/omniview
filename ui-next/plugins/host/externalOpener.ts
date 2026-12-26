import { ExternalURLRefusedError } from '@omniviewdev/runtime/api';
import type { OpenExternalRefusalV1, OpenExternalResultV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { createContext } from 'react';
import { createBurst, MAX_NEW_TABS, NEW_TAB_WINDOW_MS } from './openLimits';

// What a page's `openExternal` and the kit's `ExternalLink` ask of the window: an address outside the app, for a person's press. The address itself is checked by the host's opener alone (`backend/pkg/opener`). What is asked here is a guard against
// mistakes (a call from an effect, a loop), and none against script: the code of a plugin shares the window and can reach what the window can.

export type ExternalOpen = (address: string) => Promise<OpenExternalResultV1>;

export type ExternalOpenerDeps = {
  /** The host's opener: rejects with `ExternalURLRefusedError` for an address it does not open. */
  readonly open: (address: string) => PromiseLike<void> | void;
  readonly userActivation: () => boolean | undefined;
  /** Whether this window has the focus. */
  readonly focused: () => boolean;
};

/** Opens addresses for the pages of a window. Null: this window has no way to. */
export const ExternalOpenContext = createContext<ExternalOpen | null>(null);

const HOST_REASONS: ReadonlySet<string> = new Set<OpenExternalRefusalV1>(['scheme', 'userinfo', 'own-server', 'malformed', 'too-long']);
const isHostReason = (reason: string): reason is OpenExternalRefusalV1 => HOST_REASONS.has(reason);

const refused = (reason: OpenExternalRefusalV1): OpenExternalResultV1 => ({ ok: false, reason });

/** How long the host has to start the browser. After it the link says so, and the next press is taken. */
export const OPEN_TIMEOUT_MS = 5000;

/** One address at a time, and as many in a second as a page may open tabs. */
export function createExternalOpener({ open, userActivation, focused }: ExternalOpenerDeps): ExternalOpen {
  const burst = createBurst(MAX_NEW_TABS, NEW_TAB_WINDOW_MS);
  let opening = false;
  return async (address) => {
    if (userActivation() !== true) {
      return refused('no-press');
    }

    if (!focused()) {
      return refused('not-in-front');
    }

    if (typeof address !== 'string') {
      return refused('malformed');
    }

    if (opening) {
      return refused('busy');
    }

    if (!burst().allowed) {
      return refused('too-many');
    }

    opening = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    try {
      const late = new Promise<'late'>((settle) => {
        timer = setTimeout(() => {
          settle('late');
        }, OPEN_TIMEOUT_MS);
      });
      return await Promise.race([open(address), late]) === 'late' ? refused('timeout') : { ok: true };
    } catch (error) {
      return refused(error instanceof ExternalURLRefusedError && isHostReason(error.reason) ? error.reason : 'failed');
    } finally {
      clearTimeout(timer);
      opening = false;
    }
  };
}
