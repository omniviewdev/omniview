/**
 * What this window last read of each current value, so that a table or a page which comes to an object again has something to show before its own read answers. It holds the results that the reads made, never copies, under the subject with its
 * incarnation: an object made again never finds the one before. It is bounded in pairs and in age. It drops what it holds of a connection that is no longer connected, is removed, signs in or reaches otherwise than it did, or whose read loses
 * access, of a plugin that stops, and all of it when events may have been lost.
 */

import { Events } from '@wailsio/runtime';
import type { Connection } from '../bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
import { isSilent } from '../connection/silentSentence';
import { parseAppError } from '../errors/parseAppError';
import { onEventsReconnect } from '../eventsReconnect';
import type { SignalResult } from './useSignalQuery';

const MAX_PAIRS = 4096;
const MAX_AGE_MS = 600_000;

export interface LastSignal {
  readonly result: SignalResult;
  /** When it was read, in milliseconds since the Unix epoch. */
  readonly readAt: number;
  /** It is older than two intervals of the read that made it: it may no longer be true, and is never shown as if it were. */
  readonly old: boolean;
}

/** Whose a value is. */
interface Owner {
  readonly plugin: string;
  readonly connection: string;
  readonly signal: string;
}

const seen = new Map<
  string,
  Owner & {
    readonly result: SignalResult;
    readonly readAt: number;
    readonly liveMs: number;
    readonly asked: boolean;
  }
>();
let listening: Array<() => void> = [];
/**
 * Each plugin whose values have been held, and what each of its connections said when its list was last heard. Its list is heard from then on, also while nothing is held: what a connection said before is what tells a changed one.
 */
const followed = new Map<string, Map<string, string>>();

export function forget(gone: (owner: Owner) => boolean): void {
  for (const [key, entry] of seen) {
    if (gone(entry)) {
      seen.delete(key);
    }
  }
  if (seen.size === 0) {
    listening.forEach((stop) => {
      stop();
    });
    listening = [];
  }
}

/** What of a connection says whom and what it reaches: not its name, its labels or when it was refreshed. */
const reaches = ({ data, keys, signIn }: Connection): string =>
  JSON.stringify([data, keys, signIn]);

/**
 * A plugin tells its connections again when one is added, removed or changed, and says no other word of a removal. Values go with a connection that is gone or reaches otherwise than it did; one that was not heard of before cannot be told
 * from a changed one, so its values go too.
 */
function follow(plugin: string): void {
  if (followed.has(plugin)) {
    return;
  }
  const said = new Map<string, string>();
  followed.set(plugin, said);
  Events.On(`${plugin}/connection/sync`, ({ data }) => {
    const told = new Map(
      ((data ?? []) as Connection[]).map((connection) => [connection.id, reaches(connection)]),
    );
    const changed = new Set<string>();
    for (const entry of seen.values()) {
      if (
        entry.plugin === plugin &&
        (!told.has(entry.connection) || told.get(entry.connection) !== said.get(entry.connection))
      ) {
        changed.add(entry.connection);
      }
    }
    said.clear();
    for (const [connection, how] of told) {
      said.set(connection, how);
    }
    forget((owner) => owner.plugin === plugin && changed.has(owner.connection));
  });
}

function listen(): void {
  if (listening.length > 0) {
    return;
  }
  listening = [
    Events.On('connection/status', ({ data }) => {
      // A server that stopped answering ends nothing of what was read of it: its rows stay, and so do their last values.
      const silent =
        data.status === 'FAILED' &&
        data.since != null &&
        isSilent(parseAppError(data.error).code, Date.parse(data.since));
      if (data.status !== 'CONNECTED' && !silent) {
        forget(
          ({ plugin, connection }) => plugin === data.pluginID && connection === data.connectionID,
        );
      }
    }),
    Events.On('plugin/state_change', ({ data }) => {
      if (data.to !== 'Running') {
        forget(({ plugin }) => plugin === data.pluginID);
      }
    }),
    Events.On('plugin/crash', ({ data }) => {
      forget(({ plugin }) => plugin === data.pluginID);
    }),
    onEventsReconnect(() => {
      forget(() => true);
    }),
  ];
}

/** Takes what a read answered of one pair. One that could not be read leaves what was seen; any other answer without a value ends it. `asked`: a person asked for the read while live values were off. */
export function remember(
  key: string,
  owner: Owner,
  result: SignalResult | undefined,
  liveMs: number,
  asked: boolean,
): void {
  if (result?.status === 'failed') {
    return;
  }
  seen.delete(key);
  if (result?.status !== 'ok') {
    return;
  }
  seen.set(key, { ...owner, result, readAt: Date.now(), liveMs, asked });
  if (seen.size > MAX_PAIRS) {
    seen.delete(seen.keys().next().value as string);
  }
  listen();
  follow(owner.plugin);
}

/** What was last read of a pair: old once it is older than it was live for, and at once where nothing is live (`off`), unless a person asked for it then. */
export function recall(key: string, off: boolean): LastSignal | undefined {
  const entry = seen.get(key);
  if (entry === undefined) {
    return undefined;
  }
  const age = Date.now() - entry.readAt;
  if (age > MAX_AGE_MS) {
    seen.delete(key);
    return undefined;
  }
  return {
    result: entry.result,
    readAt: entry.readAt,
    old: (off && !entry.asked) || age > entry.liveMs,
  };
}
