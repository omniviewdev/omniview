declare const OMNIVIEW_BUILD_CHANNEL: string | undefined;

const CHANNEL = typeof OMNIVIEW_BUILD_CHANNEL === 'undefined' ? '' : OMNIVIEW_BUILD_CHANNEL;

const hasBareNames = (channel: string): boolean => channel === '' || channel === 'stable';

/** Names the keys of one channel's app. The stable app, and a build that says no channel, have the bare names. */
export const keyIn =
  (channel: string) =>
  (key: string): string =>
    hasBareNames(channel) ? key : `${channel}/${key}`;

/** The name of a key of `localStorage` in this app. The apps of all channels have one bundle id and one origin, and so one `localStorage`. */
export const ownKey = keyIn(CHANNEL);

/** What a channel starts from. Not the panels that were starting (`ov.panel.starting:`): such a mark can be of another app, and would keep a sound panel closed. */
const SHARED = ['ov.home.away', 'ov.sources.used:'];

/** Up to 0.38 the apps of all channels wrote the bare names. Another channel than stable takes what it finds there once, and then reads and writes only its own. */
export function startFromShared(channel: string, storage: Storage): void {
  const own = keyIn(channel);
  const started = own('ov.started');
  if (hasBareNames(channel) || storage.getItem(started) !== null) {
    return;
  }

  for (const key of Object.keys(storage)) {
    // One that is there is of a start that was cut off, and may be newer.
    if (SHARED.some((name) => key.startsWith(name)) && storage.getItem(own(key)) === null) {
      storage.setItem(own(key), storage.getItem(key) ?? '');
    }
  }

  storage.setItem(started, '1');
}

try {
  startFromShared(CHANNEL, window.localStorage);
} catch {
  // A window that keeps nothing has nothing to start from.
}
