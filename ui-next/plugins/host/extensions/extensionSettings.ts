import { SettingsService } from '@omniviewdev/runtime/api';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import {
  HOST_SCOPE,
  type HostCommit,
  type HostSnapshot,
} from '../../../shell/settings/model/types';
import { onHostCategories } from '../../../shell/settings/changes';
import { sameSwitches, type ExtensionSwitches } from './extensionAuthority';

// The switches of UI extension points as the window reads them (EX5a, decision A28): two settings of the host's own settings service, category `extensions` (`internal/settings/extensions.go`, declared by the next shell's host only), kept in its store like every other setting.
// Settings draws the first one (`enabled`: every extension); the Extensions page writes the second (`disabled`: a JSON list of qualified offer IDs, `<plugin>/<offer>`). They are a recovery control: nothing is off until a person turns it off, nothing asks them anything, and a
// host that cannot be asked, or that declares no such category, leaves everything on. The store keeps the last answer for as long as something listens, asks the host again on its `settings/changed` for this category and when the events connection comes back (nothing told meanwhile is
// replayed), and asks again after a read that failed, so that the switches a person set are not lost for the life of the window to one failed read.
//
// What the store holds is what is LIVE. A write the host saved and did not take into effect (`applied: false`, or an outcome it cannot vouch for, as the Settings session reads them) is not: the answer says so with the host's own sentence, the store keeps what was live, and
// the host's reads, which show what it saved, are not taken for live until they show something else or a write takes effect.

/** How long the first answer of the host is waited for: past it the window goes on with nothing off, and takes the answer as any other when it comes. */
const SETTLE_MS = 1_500;

/** The waits before a question that failed is asked again, one for each try (the Settings session's own): a host that cannot be asked for their sum is left alone until its next event. */
const RETRY_WAITS_MS: readonly number[] = [500, 1_000, 2_000, 4_000, 8_000];

const ENABLED = 'extensions.enabled';
const DISABLED = 'extensions.disabled';
const CATEGORY = 'extensions';

/** What a write that the host could not vouch for says when the host gave no sentence of its own. */
const NOT_VOUCHED = 'The host did not say that the change took effect.';

const NOTHING_OFF: ExtensionSwitches = Object.freeze({
  enabled: true,
  disabled: new Set<string>(),
});

export type ExtensionSettingsClient = {
  /** The host's snapshot of its own settings. */
  readonly snapshot: () => Promise<HostSnapshot>;
  /** Commits values by `category.setting`, as the settings service takes them. */
  readonly commit: (values: Readonly<Record<string, unknown>>) => Promise<HostCommit>;
  /** Listens for a change of the HOST's settings (a plugin's are not the switches'). Answers the function that stops it. */
  readonly onChanged: (listener: () => void) => () => void;
  /** Listens for the page's events connection coming back after it dropped. Answers the function that stops it. */
  readonly onReconnect: (listener: () => void) => () => void;
};

/** What the host answered to a write. */
export type SwitchWrite = {
  /** False when the host saved the change and did not take it into effect, or could not say that it did: the store then keeps what is live. */
  readonly applied: boolean;
  /** The host's own sentence for the person when it is not applied; empty when it is. */
  readonly message: string;
};

export type ExtensionSettings = {
  /** What is live now: nothing off until the host says otherwise. The same object until that changes. */
  readonly getSnapshot: () => ExtensionSwitches;
  /** Tells when what is live changes. The first listener starts the reading and the host's events; the last one to go stops listening. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Resolves once the host has answered its newest question, or could not, or after `SETTLE_MS`: so that a window goes on with the switches it was left with, and never waits for good. It never rejects. */
  readonly settled: () => Promise<void>;
  /** Turns one offer, by its qualified ID, off or on. It writes the host's own list as it is now, one change after another. Rejects with the host's refusal; answers whether the host took the change into effect, and why not when it did not. */
  readonly setOfferOff: (offer: string, off: boolean) => Promise<SwitchWrite>;
  /** Turns every extension on or off. Rejects with the host's refusal; answers whether the host took the change into effect, and why not when it did not. */
  readonly setEnabled: (on: boolean) => Promise<SwitchWrite>;
};

/** The offers a stored list names: nothing for text that is not a list, and no entry that is not a string. The host refuses to store anything else, so this reads what an older host or a file edited by hand could leave. */
function offersOf(text: unknown): ReadonlySet<string> {
  if (typeof text !== 'string') {
    return new Set();
  }

  try {
    const list: unknown = JSON.parse(text);
    return new Set(
      Array.isArray(list) ? list.filter((id): id is string => typeof id === 'string') : [],
    );
  } catch {
    return new Set();
  }
}

/** The switches a snapshot holds, and nothing for one that has none (a host that declares no such category, or a commit whose snapshot could not be made): what is not said is not "on". Anything but an explicit `false` leaves the extensions on. */
function switchesOf(snapshot: HostSnapshot): ExtensionSwitches | undefined {
  const held = snapshot.categories.extensions?.settings;
  if (held === undefined) {
    return undefined;
  }

  const read = (id: string): unknown => held[id]?.value ?? held[id]?.default;
  return { enabled: read('enabled') !== false, disabled: offersOf(read('disabled')) };
}

/** The store of the switches over the host's settings client. */
export function createExtensionSettings(client: ExtensionSettingsClient): ExtensionSettings {
  const listeners = new Set<() => void>();
  let current = NOTHING_OFF;
  /** What the host saved and did not take into effect, or could not vouch for: its reads show it, and it is not live, so a read that shows exactly it is not published. Another state, or a write that takes effect, ends it. */
  let unapplied: ExtensionSwitches | undefined;
  let asked = 0;
  let stops: Array<() => void> = [];
  /** The question on its way, if any, and the promise of its end (an answer, or the host's failure). */
  let inflight: Promise<void> | undefined;
  /** The writes so far: each waits for the one before it, so that two changes made at once are both kept. */
  let writing: Promise<unknown> = Promise.resolve();
  /** The questions that failed one after another, and the timer of the next try. */
  let failures = 0;
  let retry: ReturnType<typeof setTimeout> | undefined;

  const publish = (next: ExtensionSwitches): void => {
    if (sameSwitches(next, current)) {
      return;
    }

    current = next;
    for (const listener of [...listeners]) {
      if (listeners.has(listener)) {
        listener();
      }
    }
  };

  /** What a read of the host said: live, unless it is exactly what the host saved and did not take into effect. A host that declares no such category says nothing. */
  const hear = (snapshot: HostSnapshot): void => {
    const next = switchesOf(snapshot);
    if (next === undefined || (unapplied !== undefined && sameSwitches(next, unapplied))) {
      return;
    }

    unapplied = undefined;
    publish(next);
  };

  /** What the host answered to a write is the newest it said, and a question asked before it can no longer publish its answer: live when the host took the change into effect, and only saved when it did not. */
  const wrote = (commit: HostCommit): SwitchWrite => {
    asked += 1;
    const next = switchesOf(commit.snapshot);
    if (commit.applied && !commit.uncertain) {
      unapplied = undefined;
      if (next !== undefined) {
        publish(next);
      }

      return { applied: true, message: '' };
    }

    unapplied = next;
    return { applied: false, message: commit.message === '' ? NOT_VOUCHED : commit.message };
  };

  const ask = async (): Promise<void> => {
    clearTimeout(retry);
    asked += 1;
    const mine = asked;
    const done = client
      .snapshot()
      .then(
        (snapshot) => {
          if (mine === asked) {
            failures = 0;
            hear(snapshot);
          }
        },
        (error: unknown) => {
          if (mine !== asked) {
            return;
          }

          if (failures === 0) {
            console.warn('[extensions] the extension switches could not be read', error);
          }

          // Nothing is off for now, and the host is asked again soon, while somebody listens.
          const wait: number | undefined = RETRY_WAITS_MS[failures];
          failures += 1;
          if (wait !== undefined && listeners.size > 0) {
            retry = setTimeout(() => {
              void ask();
            }, wait);
          }
        },
      )
      .then(() => {
        if (inflight === done) {
          inflight = undefined;
        }
      });
    inflight = done;
    return done;
  };

  const queue = async <T>(write: () => Promise<T>): Promise<T> => {
    const result = writing.then(write);
    writing = result.catch(() => undefined);
    return result;
  };

  return {
    getSnapshot: () => current,
    subscribe: (listener) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        const again = () => {
          void ask();
        };

        stops = [client.onChanged(again), client.onReconnect(again)];
        failures = 0;
        // A question already on its way (`settled` asked it) is the answer this listener needs.
        void (inflight ?? ask());
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          clearTimeout(retry);
          for (const stop of stops) {
            stop();
          }

          stops = [];
        }
      };
    },
    settled: async () => {
      void (inflight ?? ask());
      // Until no question is on its way: a newer question replaces the one this waited for, and the older answer is dropped without being published.
      const answer = (async () => {
        while (inflight !== undefined) {
          await inflight;
        }
      })();
      let timer: ReturnType<typeof setTimeout> | undefined;
      const late = new Promise<void>((resolve) => {
        timer = setTimeout(resolve, SETTLE_MS);
      });
      try {
        await Promise.race([answer, late]);
      } finally {
        clearTimeout(timer);
      }
    },
    setEnabled: async (on) => queue(async () => wrote(await client.commit({ [ENABLED]: on }))),
    setOfferOff: async (offer, off) =>
      queue(async () => {
        // The host's list as it is now, not what this window last heard and not what is live: another window may have changed it, a change that the host saved without taking it into effect is still in it, and a write replaces the whole list.
        const fresh = await client.snapshot();
        asked += 1;
        hear(fresh);
        const held = switchesOf(fresh)?.disabled ?? current.disabled;
        // A change that is only saved is written again: the host may take it into effect this time.
        if (held.has(offer) === off && unapplied === undefined) {
          return { applied: true, message: '' };
        }

        const next = new Set(held);
        if (off) {
          next.add(offer);
        } else {
          next.delete(offer);
        }

        return wrote(await client.commit({ [DISABLED]: JSON.stringify([...next].toSorted()) }));
      }),
  };
}

/** The host's settings service as the switches read it: the runtime's own calls and its `settings/changed`, for the commits that wrote to the `extensions` category and no others. */
const hostClient: ExtensionSettingsClient = {
  snapshot: async () => SettingsService.GetSnapshot(HOST_SCOPE),
  commit: async (values) => SettingsService.Commit(HOST_SCOPE, values),
  onChanged: (listener) => onHostCategories(Events, [CATEGORY], listener),
  onReconnect: (listener) => onEventsReconnect(listener),
};

/** The store of the app: the host's settings service. */
export const createHostExtensionSettings = (): ExtensionSettings =>
  createExtensionSettings(hostClient);
