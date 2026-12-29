import { describe, expect, it, vi } from 'vitest';
import { makeNotices } from '../../../shell/core/notices/testing';
import {
  NOTICED_SETTING,
  createRecordedStore,
  type RecordedClient,
  type RecordedState,
} from '../../../shell/settings/model/recordedConnections';
import { category, recordedState, setting } from '../../../shell/settings/model/testing';
import type { HostCommit, HostSnapshot } from '../../../shell/settings/model/types';
import { wordsOf } from '@omniviewdev/runtime/ui/testing';
import {
  RECORDING_NOTICE,
  watchRecordingNotice,
  type RecordingNoticeSource,
} from './recordingNotice';

// A profile whose history records every connection is told once, in a notice with one sentence and one command, that recording began, and the host remembers that it was told. A person who chose their connections before there was a mode, one who
// chose a mode, and a history that is off are not told anything: for them recording did not begin. The sentence says what is kept and where. Invented names (Acme, east).

/** What a window's store of the setting is, as the notice reads it: the test changes the state and says what was remembered. */
function source(initial: RecordedState, fails = false) {
  let state = initial;
  const listeners = new Set<() => void>();
  const marked: boolean[] = [];
  const store: RecordingNoticeSource = {
    getSnapshot: () => state,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    markNoticed: async () => {
      marked.push(true);
      if (fails) {
        throw new Error('The recorded connections could not be saved.');
      }
    },
  };
  return {
    store,
    marked,
    set: (next: RecordedState) => {
      state = next;
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

const DUE = recordedState([], { mode: 'all', noticed: false });

describe('the notice that recording began', () => {
  it('is shown once to a profile that records every connection and was not told, with a command that opens the Resource history page, and is remembered', () => {
    const notices = makeNotices();
    const opened: string[] = [];
    const recorded = source(DUE);

    watchRecordingNotice(recorded.store, notices.store, (target) => opened.push(target));

    const [record, ...others] = notices.store.getSnapshot().recent;
    expect(others).toEqual([]);
    expect(record).toMatchObject({
      title: 'Recording connections',
      severity: 'info',
      initiator: 'system',
    });
    expect(record?.actions.map((action) => action.label)).toEqual(['Settings']);
    expect(
      recorded.marked,
      'the host is told, so that no window and no launch shows it again',
    ).toEqual([true]);
    expect(opened).toEqual([]);
    notices.store.run(record?.id ?? '', 'settings');
    expect(opened, 'the command opens the page that says what recording is').toEqual([
      '/settings?category=graphHistory',
    ]);
  });

  it('says in one sentence what is kept and where', () => {
    const notices = makeNotices();
    watchRecordingNotice(source(DUE).store, notices.store, () => undefined);

    const [record] = notices.store.getSnapshot().recent;
    expect(wordsOf(record?.title ?? '')).toHaveLength(2);
    expect(record?.title).toBe(RECORDING_NOTICE.title);
    expect(record?.text).toBe(
      'Changes to the resources of your connections are saved on this computer.',
    );
    expect(record?.details).toBe('');
    expect(record?.actions).toHaveLength(1);
  });

  it('is not shown for a profile that was told, that chose its connections (the mode is `chosen`), or whose history is off', () => {
    const cases: ReadonlyArray<readonly [string, RecordedState]> = [
      ['told', recordedState([], { mode: 'all', noticed: true })],
      [
        'chosen',
        recordedState([{ plugin: 'acme', connection: 'east' }], { mode: 'chosen', noticed: false }),
      ],
      ['off', recordedState([], { mode: 'all', noticed: false, on: false })],
      ['loading', recordedState([], { mode: 'all', noticed: false, phase: 'loading' })],
      ['failed', recordedState([], { mode: 'all', noticed: false, phase: 'failed' })],
    ];
    for (const [name, state] of cases) {
      const notices = makeNotices();
      const recorded = source(state);

      watchRecordingNotice(recorded.store, notices.store, () => undefined);

      expect(notices.store.getSnapshot().recent, name).toEqual([]);
      expect(recorded.marked, name).toEqual([]);
    }
  });

  it('is shown when it becomes due: the settings are read, or the history is turned on, and not before', () => {
    const notices = makeNotices();
    const recorded = source(recordedState([], { mode: 'all', noticed: false, phase: 'loading' }));
    watchRecordingNotice(recorded.store, notices.store, () => undefined);
    expect(notices.store.getSnapshot().recent).toEqual([]);

    recorded.set(recordedState([], { mode: 'all', noticed: false, on: false }));
    expect(notices.store.getSnapshot().recent, 'the history is off: nothing began').toEqual([]);

    recorded.set(recordedState([], { mode: 'all', noticed: false }));
    expect(notices.store.getSnapshot().recent).toHaveLength(1);
    expect(recorded.marked).toEqual([true]);
  });

  it('is shown once for the window, whatever the settings say after', () => {
    const notices = makeNotices();
    const recorded = source(DUE);
    watchRecordingNotice(recorded.store, notices.store, () => undefined);

    // The host has not answered the write yet, and the state changes again.
    recorded.set(
      recordedState([{ plugin: 'acme', connection: 'east' }], { mode: 'all', noticed: false }),
    );
    recorded.set(recordedState([], { mode: 'all', noticed: false, on: false }));
    recorded.set(recordedState([], { mode: 'all', noticed: false }));

    expect(notices.store.getSnapshot().recent).toHaveLength(1);
    expect(recorded.marked).toHaveLength(1);
  });

  it('stops watching when it is stopped', () => {
    const notices = makeNotices();
    const recorded = source(recordedState([], { mode: 'all', noticed: false, phase: 'loading' }));
    const stop = watchRecordingNotice(recorded.store, notices.store, () => undefined);

    stop();
    recorded.set(DUE);

    expect(notices.store.getSnapshot().recent).toEqual([]);
  });

  it('is shown all the same when the host cannot remember it, and the failure to remember is nobody’s error', async () => {
    const notices = makeNotices();
    const recorded = source(DUE, true);

    watchRecordingNotice(recorded.store, notices.store, () => undefined);
    await Promise.resolve();

    expect(notices.store.getSnapshot().recent).toHaveLength(1);
    expect(recorded.marked).toEqual([true]);
  });
});

describe('the notice, over the host that remembers it', () => {
  /** A profile's settings, held by the host: every window reads them, and a window that writes is read by the next. */
  function profile(initial: { noticed: boolean; record: string }) {
    const held = { ...initial };
    const snapshot = (): HostSnapshot => ({
      categories: {
        graphHistory: category('graphHistory', 'Resource history', '', 'LuHistory', [
          setting('record', 'text', 'Record', '', held.record),
          setting('connections', 'text', 'Recorded connections', '', '[]'),
          setting('excluded', 'text', 'Left-out connections', '', '[]'),
          setting('noticed', 'toggle', 'Recording notice', '', held.noticed),
        ]),
      },
    });
    const commits: Array<Readonly<Record<string, unknown>>> = [];
    const client: RecordedClient = {
      snapshot: async () => snapshot(),
      commit: async (_scope, values): Promise<HostCommit> => {
        commits.push(values);
        if (typeof values[NOTICED_SETTING] === 'boolean') {
          held.noticed = values[NOTICED_SETTING];
        }

        return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
      },
      onChanged: () => () => undefined,
    };
    return { client, commits };
  }

  /** A window: its own store of the setting over the profile's host, and its own notices. */
  async function window(host: RecordedClient) {
    const notices = makeNotices();
    const recorded = createRecordedStore(host);
    const stop = watchRecordingNotice(recorded, notices.store, () => undefined);
    await vi.waitFor(() => {
      expect(recorded.getSnapshot().phase).toBe('ready');
    });
    await Promise.resolve();
    return { notices, stop, recorded };
  }

  it('is shown by the first window of a fresh profile, and by no window after it, in this launch or another', async () => {
    const host = profile({ noticed: false, record: 'all' });

    const first = await window(host.client);
    await vi.waitFor(() => {
      expect(host.commits).toEqual([{ [NOTICED_SETTING]: true }]);
    });
    const second = await window(host.client);
    first.stop();
    second.stop();

    expect(first.notices.store.getSnapshot().recent).toHaveLength(1);
    expect(second.notices.store.getSnapshot().recent, 'the profile was told').toEqual([]);
    expect(host.commits, 'and nothing was written again').toHaveLength(1);
  });

  it('is never shown to a profile that chose its connections, and writes nothing for it', async () => {
    const host = profile({ noticed: false, record: 'chosen' });

    const only = await window(host.client);
    only.stop();

    expect(only.notices.store.getSnapshot().recent).toEqual([]);
    expect(host.commits).toEqual([]);
  });
});
