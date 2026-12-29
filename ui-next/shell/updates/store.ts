import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type { Release } from '../whats-new/core/types';
import {
  NO_PLUGIN_UPDATES,
  parseActiveWork,
  parsePluginUpdates,
  parseProgress,
  parseStatus,
  type ActiveWork,
  type DownloadProgress,
  type PluginUpdateRefusal,
  type PluginUpdates,
  type UpdateClient,
  type UpdateStatus,
} from './types';
import { toldByNotes } from './types';

// The window's one model of updates: the app's status, the plugins' updates, the restart question and whether the dialog is open. Framework-free, over an injected client. Nothing polls: the host's events say what changed.

/** How long after the window starts the plugin updates are read, when the host has not said the plugins finished loading. */
export const PLUGIN_READ_IDLE_MS = 3000;
/** How often a modal that keeps the dialog away is looked for again. */
export const MODAL_RETRY_MS = 500;
/** How long an accepted restart may leave the window up. Longer than the 30 s the host's helper waits for the old process. */
export const RESTART_WAIT_MS = 45_000;

// The states in which the host is already at work on an update. A staged one (`ready`) is not among them: a check looks for something newer than it.
export const BUSY_STATES: ReadonlySet<string> = new Set([
  'checking',
  'downloading',
  'verifying',
  'installing',
]);
const WORK_REFUSAL = 'active work would be lost';

export type Restart = {
  readonly phase: 'none' | 'reading' | 'confirm' | 'restarting' | 'stuck';
  readonly work: readonly ActiveWork[];
};

export type UpdatesSnapshot = {
  /** Undefined until the host has answered. */
  readonly status: UpdateStatus | undefined;
  /** Whether this window owns the dialog; undefined until it is known. */
  readonly main: boolean | undefined;
  readonly progress: DownloadProgress | undefined;
  readonly plugins: PluginUpdates;
  readonly checking: boolean;
  /** Every listed plugin update is being installed, one after another. */
  readonly updating: boolean;
  /** The plugin that pass is at, and how many are left with it. */
  readonly step: { readonly name: string; readonly left: number } | undefined;
  /** How many plugins the last such pass updated, and those it could not. */
  readonly updated: number;
  readonly refused: readonly PluginUpdateRefusal[];
  /** The last press for such a pass could not start it: its chunk did not load. */
  readonly unstarted: boolean;
  readonly restart: Restart;
  /** A call of this window that failed and that the host's status does not say. */
  readonly error: string;
  readonly open: boolean;
};

export type Intent = { readonly check?: boolean; readonly restart?: boolean };

export type Updates = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => UpdatesSnapshot;
  /** Starts following the host. `main` says whether this is the window that owns the dialog, the notices and the plugin updates. Answers the function that stops it. */
  readonly attach: (window: { readonly main: Promise<boolean> | boolean }) => () => void;
  /** Asks for the dialog: opened here in the main window, once no other modal is open; elsewhere the host opens it in the main window. */
  readonly request: (intent?: Intent) => void;
  readonly close: () => void;
  /** Reads the status again, after a read that failed. */
  readonly refresh: () => Promise<void>;
  readonly check: () => Promise<void>;
  readonly download: () => Promise<void>;
  /** Installs each listed plugin update, with the release the host offered for it (`updateEach.ts`). */
  readonly updateAll: () => Promise<void>;
  readonly cancel: () => Promise<void>;
  /** Restarts into the prepared update, asking first when that would end work. */
  readonly restart: () => Promise<void>;
  readonly restartAnyway: () => Promise<void>;
  readonly cancelRestart: () => void;
  readonly openURL: (url: string) => void;
  /** The releases up to that version, or nothing where they do not tell of it. Read once for a version, unless that failed. */
  readonly notesOf: (version: string) => Promise<readonly Release[] | undefined>;
  /** The same, where they were read already. A dialog that has them at its first frame moves nothing when they come. */
  readonly notesHere: (version: string) => readonly Release[] | undefined;
};

const messageOf = (error: unknown): string =>
  error instanceof Error ? error.message : String(error);
const NO_RESTART: Restart = Object.freeze({ phase: 'none', work: [] });

export function createUpdates(
  client: UpdateClient,
  options: { readonly modalOpen?: () => boolean } = {},
): Updates {
  const { modalOpen = () => false } = options;
  let snapshot: UpdatesSnapshot = {
    status: undefined,
    main: undefined,
    progress: undefined,
    plugins: NO_PLUGIN_UPDATES,
    checking: false,
    updating: false,
    step: undefined,
    updated: 0,
    refused: [],
    unstarted: false,
    restart: NO_RESTART,
    error: '',
    open: false,
  };
  const listeners = new Set<() => void>();
  const publish = (patch: Partial<UpdatesSnapshot>): void => {
    snapshot = { ...snapshot, ...patch };
    for (const listener of [...listeners]) {
      listener();
    }
  };

  let pending: Intent | undefined;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let restartWait: ReturnType<typeof setTimeout> | undefined;
  // The first read of the status, which the plugin updates wait for: it says the mode.
  let firstStatus: Promise<void> = Promise.resolve();
  // A list was read: in manual mode a changed inventory then has it read again, so that what was installed is not offered.
  let listed = false;
  // The host said it is installing the staged update: the restart is under way.
  let swapping = false;
  // The plugin updates are followed once the first read is due.
  let primed = false;
  // Only the newest answer about the status is applied: an event is newer than any read that is still on its way.
  let statusSeq = 0;
  // One plugin read at a time; what is asked meanwhile is one more read after it, so answers cannot arrive out of order.
  let wanted: 'auto' | 'check' | undefined;
  let flight: Promise<void> | undefined;
  let readDuringCheck = false;

  const readPlugins = async (kind: 'auto' | 'check'): Promise<void> => {
    wanted = wanted === 'check' ? 'check' : kind;
    flight ??= (async () => {
      while (wanted !== undefined) {
        if (wanted === 'auto') {
          await firstStatus;
          // A status that is not known may say manual.
          if (
            wanted === 'auto' &&
            (snapshot.status === undefined || snapshot.status.mode === 'manual')
          ) {
            wanted = undefined;
            continue;
          }
        }

        wanted = undefined;
        try {
          publish({ plugins: parsePluginUpdates(await client.pluginUpdates()) });
          listed = true;
        } catch (error) {
          console.warn('[updates] the plugin updates could not be read', error);
        }
      }

      flight = undefined;
    })();
    return flight;
  };

  const applyStatus = (status: UpdateStatus): void => {
    const before = snapshot.status;
    // A prepared update is installed already: `installing` after `ready` is the restart taking it. What the window shows of the update stays.
    if (before?.state === 'ready' && status.state === 'installing') {
      swapping = true;
      return;
    }

    // It came back: the restart failed after the host had accepted it.
    if (
      swapping &&
      status.state === 'ready' &&
      status.error !== '' &&
      snapshot.restart.phase === 'restarting'
    ) {
      clearTimeout(restartWait);
      publish({ restart: NO_RESTART });
    }

    swapping = false;
    publish({
      status,
      progress:
        status.state === 'downloading' && before?.state === 'downloading'
          ? snapshot.progress
          : undefined,
      ...(before?.state !== status.state ? { error: '' } : {}),
    });
    // Read before the dialog opens, so that it does not have to wait for them.
    if (
      snapshot.main === true &&
      toldByNotes(status) &&
      (before?.availableVersion !== status.availableVersion ||
        before.lastCheckedAt !== status.lastCheckedAt)
    ) {
      // Notes can come after the update, and are corrected.
      notes.delete(status.availableVersion);
      void notesOf(status.availableVersion);
    }

    // A background check follows the person's interval: it is when the plugins' updates are looked at again.
    // The first answer may come after the read that was waiting for it gave up.
    if (snapshot.main === true && primed && before === undefined && flight === undefined) {
      void readPlugins('auto');
    } else if (
      snapshot.main === true &&
      primed &&
      before !== undefined &&
      before.lastCheckedAt !== status.lastCheckedAt
    ) {
      readDuringCheck = true;
      void readPlugins('auto');
    }
  };

  const readStatus = async (): Promise<void> => {
    statusSeq += 1;
    const mine = statusSeq;
    try {
      const status = parseStatus(await client.status());
      if (mine === statusSeq) {
        applyStatus(status);
      }
    } catch (error) {
      console.warn('[updates] the update status could not be read', error);
      if (snapshot.status === undefined) {
        publish({ error: messageOf(error) });
      }
    }
  };

  /** What of a failed call the host's status does not say already: the host's text inside the call's (which Go prefixes) is shown once, as the host words it. */
  const unsaid = (error: unknown): string => {
    const message = messageOf(error);
    const said = snapshot.status?.error ?? '';
    return said !== '' && (message.includes(said) || said.includes(message)) ? '' : message;
  };

  /** A check or download that failed: the host's status says why, and what it does not say is shown from the call. */
  const failed = async (error: unknown): Promise<void> => {
    await readStatus();
    if (snapshot.status?.canceled !== true) {
      publish({ error: unsaid(error) });
    }
  };

  const check = async (): Promise<void> => {
    if (snapshot.checking) {
      return;
    }

    publish({ checking: true, error: '' });
    readDuringCheck = false;
    try {
      if (snapshot.status === undefined) {
        await readStatus();
      }

      const state = snapshot.status?.state;
      if (state !== 'unconfigured' && !BUSY_STATES.has(state ?? '')) {
        try {
          await client.check();
          await readStatus();
        } catch (error) {
          await failed(error);
        }
      }
    } finally {
      publish({ checking: false });
    }

    // A new check time has had them read already, except in manual mode, where only this read does.
    if (snapshot.main === true && (!readDuringCheck || snapshot.status?.mode === 'manual')) {
      await readPlugins('check');
    }
  };

  const download = async (): Promise<void> => {
    publish({ error: '' });
    try {
      await client.download();
      await readStatus();
    } catch (error) {
      await failed(error);
    }
  };

  const updateAll = async (): Promise<void> => {
    if (snapshot.updating) {
      return;
    }

    publish({ updating: true, step: undefined, updated: 0, refused: [], unstarted: false });
    // A chunk of its own, loaded at the press.
    const chunk = await import('./updateEach').catch((error: unknown) => {
      console.warn('[updates] the update of the plugins could not be loaded', error);
      return undefined;
    });
    if (chunk === undefined) {
      publish({ updating: false, unstarted: true });
      return;
    }

    try {
      const { installed, ...pass } = await chunk.updateEach(snapshot.plugins.available, {
        install: client.install,
        read: async () => readPlugins('check'),
        offers: () => snapshot.plugins.available,
        at: (name, left) => {
          publish({ step: { name, left } });
        },
      });
      // Where the offers could not be read again, what was installed is still listed: it is no offer any more.
      publish({
        ...pass,
        plugins: {
          ...snapshot.plugins,
          available: snapshot.plugins.available.filter((offer) => !installed.has(offer)),
        },
      });
    } catch (error) {
      console.warn('[updates] the plugins could not be updated', error);
    } finally {
      publish({ updating: false, step: undefined });
    }
  };

  const notes = new Map<string, Promise<readonly Release[] | undefined>>();
  const notesRead = new Map<string, readonly Release[]>();
  const notesHere = (version: string) => notesRead.get(version);
  const notesOf = async (version: string): Promise<readonly Release[] | undefined> => {
    const kept = notes.get(version);
    if (kept !== undefined) {
      return kept;
    }

    // A check that came meanwhile reads them again: what an older one brings later is not the newest.
    const isNewest = (): boolean => notes.get(version) === read;
    const forget = (): void => {
      if (isNewest()) {
        notes.delete(version);
      }
    };

    const read = (async () => {
      try {
        const [{ releasesOf, tellsAll, withOwn }, { releases: own }, answer] = await Promise.all([
          import('../whats-new/core/wire'),
          import('virtual:releases'),
          client.releaseNotes(),
        ]);
        const running = snapshot.status?.version;
        const sent = releasesOf(answer);
        const all = running === undefined ? sent : withOwn(sent, own, running);
        // Half of what is new is no answer to what is new.
        if (!tellsAll(all, running ?? version, version)) {
          // They can come after the update.
          forget();
          return undefined;
        }

        if (isNewest() || !notesRead.has(version)) {
          notesRead.set(version, all);
        }

        return all;
      } catch (error) {
        // An update is offered without them. The next look asks again.
        console.warn('[updates] the release notes could not be read', error);
        forget();
        return undefined;
      }
    })();
    notes.set(version, read);
    return read;
  };

  const cancel = async (): Promise<void> => {
    try {
      await client.cancel();
    } catch (error) {
      publish({ error: messageOf(error) });
    }
  };

  const perform = async (despiteActiveWork: boolean): Promise<void> => {
    publish({ restart: { phase: 'restarting', work: snapshot.restart.work }, error: '' });
    try {
      await client.restart(despiteActiveWork);
      // The host accepted. A quit that is held up would leave a window that cannot be used.
      if (snapshot.restart.phase === 'restarting') {
        restartWait = setTimeout(() => {
          publish({ restart: { phase: 'stuck', work: [] } });
        }, RESTART_WAIT_MS);
      }
    } catch (error) {
      if (!messageOf(error).includes(WORK_REFUSAL)) {
        const { code, detail } = parseAppError(error);
        await readStatus();
        // A person who kept what runs took the restart back: there is nothing to say.
        publish({
          restart: NO_RESTART,
          error:
            code === 'DECLINED' ? '' : code === 'CONFIRMATION_UNAVAILABLE' ? detail : unsaid(error),
        });
        return;
      }

      // Work started after the list was read: the person is asked again, with what there is now.
      try {
        publish({
          restart: { phase: 'confirm', work: parseActiveWork(await client.activeWork()) },
        });
      } catch (readError) {
        publish({ restart: NO_RESTART, error: messageOf(readError) });
      }
    }
  };

  const restart = async (): Promise<void> => {
    if (snapshot.restart.phase !== 'none') {
      return;
    }

    publish({ restart: { phase: 'reading', work: [] }, error: '' });
    try {
      const work = parseActiveWork(await client.activeWork());
      // The person may have closed the question while the list was on its way.
      if ((snapshot.restart.phase as Restart['phase']) !== 'reading') {
        return;
      }

      if (work.length > 0) {
        publish({ restart: { phase: 'confirm', work } });
        return;
      }
    } catch (error) {
      publish({ restart: NO_RESTART, error: messageOf(error) });
      return;
    }

    await perform(false);
  };

  const run = (intent: Intent): void => {
    if (intent.check === true && !BUSY_STATES.has(snapshot.status?.state ?? '')) {
      void check();
    }

    if (intent.restart === true) {
      void restart();
    }
  };

  const tryOpen = (): void => {
    clearTimeout(retry);
    if (pending === undefined) {
      return;
    }

    if (modalOpen()) {
      // A restart asked for a while ago is not carried out when the way clears: the dialog offers it.
      pending = { check: pending.check, restart: false };
      retry = setTimeout(tryOpen, MODAL_RETRY_MS);
      return;
    }

    const intent = pending;
    pending = undefined;
    publish({ open: true });
    run(intent);
  };

  const request = (intent: Intent = {}): void => {
    if (snapshot.main === false) {
      client.showUpdates(intent.check === true).catch((error: unknown) => {
        console.warn('[updates] the main window could not be shown', error);
      });
      return;
    }

    if (snapshot.open) {
      run(intent);
      return;
    }

    pending = {
      check: pending?.check === true || intent.check === true,
      restart: pending?.restart === true || intent.restart === true,
    };
    if (snapshot.main === true) {
      tryOpen();
    }
  };

  const attach: Updates['attach'] = (window) => {
    let live = true;
    let idle: ReturnType<typeof setTimeout> | undefined;
    const prime = (): void => {
      if (primed || snapshot.main !== true) {
        return;
      }

      primed = true;
      clearTimeout(idle);
      void readPlugins('auto');
    };

    const followed = (): void => {
      if (primed) {
        void readPlugins(listed ? 'check' : 'auto');
      }
    };

    const stops = [
      client.on('update/status_changed', (data) => {
        statusSeq += 1;
        applyStatus(parseStatus(data));
      }),
      client.on('wails:updater:download-progress', (data) => {
        publish({ progress: parseProgress(data) });
      }),
      client.on('plugin/init_complete', prime),
      client.on('plugin/updates_changed', followed),
      client.on('plugin/inventory_changed', followed),
      client.on('update/open', (data) => {
        if (snapshot.main !== false) {
          request({
            check:
              typeof data === 'object' && data !== null && 'check' in data && data.check === true,
          });
        }
      }),
    ];
    const settle = (isMain: boolean): void => {
      if (!live) {
        return;
      }

      publish({ main: isMain });
      if (isMain) {
        idle = setTimeout(prime, PLUGIN_READ_IDLE_MS);
        tryOpen();
      } else if (pending !== undefined) {
        const intent = pending;
        pending = undefined;
        request(intent);
      }
    };

    if (typeof window.main === 'boolean') {
      settle(window.main);
    } else {
      window.main.then(settle, (error: unknown) => {
        // The host can still be asked to show the main window.
        console.warn('[updates] the window could not be identified', error);
        settle(false);
      });
    }

    firstStatus = readStatus();
    return () => {
      live = false;
      primed = false;
      clearTimeout(idle);
      clearTimeout(retry);
      clearTimeout(restartWait);
      for (const stop of stops) {
        stop();
      }
    };
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => snapshot,
    attach,
    request,
    close: () => {
      if (snapshot.restart.phase !== 'restarting') {
        // What a pass ended on is told once.
        publish({
          open: false,
          restart: snapshot.restart.phase === 'stuck' ? snapshot.restart : NO_RESTART,
          error: '',
          ...(snapshot.updating ? {} : { updated: 0, refused: [] }),
        });
      }
    },
    refresh: async () => {
      publish({ error: '' });
      await readStatus();
    },
    check,
    download,
    updateAll,
    cancel,
    restart,
    restartAnyway: async () => (snapshot.restart.phase === 'confirm' ? perform(true) : undefined),
    cancelRestart: () => {
      publish({ restart: NO_RESTART });
    },
    openURL: (url) => {
      client.openURL(url).catch((error: unknown) => {
        publish({ error: `Couldn’t open the link. ${messageOf(error)}` });
      });
    },
    notesOf,
    notesHere,
  };
}
