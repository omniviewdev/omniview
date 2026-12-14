import type { RailBadge, RailBadgeSource } from '../../plugins/host/hostPages';
import { needingPerson, needingWords } from './core/attention';
import { credentialsOf, revocationsOf, statusOf } from './core/read';
import type { RevocationFacts } from './core/revocations';
import type { CredentialFacts, CredentialsClient, StoreStatus } from './core/types';
import { TARGET_MISMATCH } from './core/words';
import { COALESCE_MS, type ConnectionSource, type Schedule } from './store';

// The count on the page's entry of the rail, made for the WINDOW and not for the page: the rail is on screen when the page is not, and the page's own store keeps to its rule of reading nothing while it is off the screen. So the badge keeps no page store alive. It
// listens to the host's credential events and, a moment after the first of a burst, reads three things and no more: the status (never a prompt), and, when the store is usable, the host's credentials in ONE call and the journal of the leases that are revoked. A store
// that cannot be used is not listed, as the page does not list it. The connections it counts come from the window's own store, which is read anyway. A read that fails keeps what was counted. It reads nothing while nobody listens.

/** Runs `run` after `ms` milliseconds; answers the function that cancels it. */
const timeout: Schedule = (run, ms) => {
  const handle = setTimeout(run, ms);
  return () => {
    clearTimeout(handle);
  };
};

export type RailBadgeDeps = {
  readonly client: CredentialsClient;
  readonly connections: Pick<ConnectionSource, 'getSnapshot' | 'subscribe'>;
  readonly schedule?: Schedule | undefined;
};

export function createRailBadge({ client, connections, schedule = timeout }: RailBadgeDeps): RailBadgeSource {
  const listeners = new Set<() => void>();
  let status: StoreStatus | undefined;
  let credentials: readonly CredentialFacts[] = [];
  let revocations: readonly RevocationFacts[] = [];
  let said: RailBadge | undefined;
  let counted = 0;
  let stops: Array<() => void> = [];
  let controller: AbortController | undefined;
  let cancelSchedule: (() => void) | undefined;
  let reading = false;
  let again = false;

  const tell = (): void => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const recount = (): void => {
    const next = needingPerson({ credentials, revocations, status, approvals: connections.getSnapshot().connections.filter(({ code }) => code === TARGET_MISMATCH).length });
    if (next !== counted) {
      counted = next;
      said = next === 0 ? undefined : { count: next, label: needingWords(next) };
      tell();
    }
  };

  const read = async (signal: AbortSignal): Promise<void> => {
    try {
      status = statusOf(await client.status(signal));
      if (status.usable) {
        credentials = credentialsOf(await client.allCredentials(signal));
        revocations = revocationsOf(await client.revocations(signal));
      } else {
        credentials = [];
        revocations = [];
      }
    } catch {
      // A read that failed (the store was locked between the status and the list, the host did not answer) says nothing new: the next event reads again, and what was counted stays.
      return;
    }

    if (!signal.aborted) {
      recount();
    }
  };

  const drain = async (): Promise<void> => {
    if (reading) {
      again = true;
      return;
    }

    reading = true;
    try {
      do {
        again = false;
        const run = new AbortController();
        controller = run;
        await read(run.signal);
      } while (again && !(controller?.signal.aborted));
    } finally {
      reading = false;
    }
  };

  const wake = (): void => {
    cancelSchedule?.();
    cancelSchedule = schedule(() => {
      cancelSchedule = undefined;
      void drain();
    }, COALESCE_MS);
  };

  const start = (): void => {
    stops = [
      client.onEvent((event) => {
        // A binding says nothing of what the badge counts.
        if (event.kind !== 'binding') {
          wake();
        }
      }),
      client.onReconnect?.(wake) ?? (() => undefined),
      connections.subscribe(recount),
    ];
    void drain();
  };

  const stop = (): void => {
    for (const end of stops) {
      end();
    }

    stops = [];
    cancelSchedule?.();
    cancelSchedule = undefined;
    controller?.abort();
    controller = undefined;
    again = false;
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        start();
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          stop();
        }
      };
    },
    getSnapshot: () => said,
  };
}
