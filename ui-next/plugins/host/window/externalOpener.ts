import { ExternalURLRefusedError } from '@omniviewdev/runtime/api';
import type { OpenExternalRefusalV1, OpenExternalResultV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { createContext } from 'react';

// What a page's `openExternal` and the kit's `ExternalLink` ask of the window: an address outside the app, for a person's press. The address itself is checked by the host's opener alone (`backend/pkg/opener`). What is asked here is a guard against
// mistakes (a call from an effect, a loop, a key that is held), and none against script: the code of a plugin shares the window and can reach what the window can.

export type ExternalOpen = (address: string) => Promise<OpenExternalResultV1>;

export type ExternalOpenerDeps = {
  /** The host's opener: rejects with `ExternalURLRefusedError` for an address it does not open. */
  readonly open: (address: string) => PromiseLike<void> | void;
  readonly userActivation: () => boolean | undefined;
  /** The number of the person's last press in this window (`presses.ts`). */
  readonly lastPress: () => number;
  /** Whether this window has the focus. */
  readonly focused: () => boolean;
};

/** Opens addresses for the pages of a window. Null: this window has no way to. */
export const ExternalOpenContext = createContext<ExternalOpen | null>(null);

const HOST_REASONS: ReadonlySet<string> = new Set<OpenExternalRefusalV1>([
  'scheme',
  'userinfo',
  'own-server',
  'malformed',
  'too-long',
]);
const isHostReason = (reason: string): reason is OpenExternalRefusalV1 => HOST_REASONS.has(reason);

const refused = (reason: OpenExternalRefusalV1): OpenExternalResultV1 => ({ ok: false, reason });

/** How long the host has to start the browser. After it the link says so, and the next press is taken. */
export const OPEN_TIMEOUT_MS = 10_000;

/** One address at a time, and one for each press: a press is used up when an address was opened for it, or may have been. */
export function createExternalOpener({
  open,
  userActivation,
  lastPress,
  focused,
}: ExternalOpenerDeps): ExternalOpen {
  let used: number | undefined;
  let opening = false;
  return async (address) => {
    const press = lastPress();
    if (userActivation() !== true || press === used) {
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

    opening = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    try {
      const late = new Promise<'late'>((settle) => {
        timer = setTimeout(() => {
          settle('late');
        }, OPEN_TIMEOUT_MS);
      });
      const answer = await Promise.race([open(address), late]);
      used = press;
      return answer === 'late' ? refused('timeout') : { ok: true };
    } catch (error) {
      return refused(
        error instanceof ExternalURLRefusedError && isHostReason(error.reason)
          ? error.reason
          : 'failed',
      );
    } finally {
      clearTimeout(timer);
      opening = false;
    }
  };
}
