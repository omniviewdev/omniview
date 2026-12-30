import type { GraphHistoryInfo, GraphHistoryRecordedType } from '@omniviewdev/runtime/models';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { hostAccess, nothingRecorded } from './recordedAccess';

// What the host says of a connection's recording, read as the Graph page reads it: a connection that is connected and has planned kinds but follows none records nothing, and it is "no access" when every kind is one its own access cannot
// read and "can't record" otherwise. The call is cancelled when the signal aborts. Invented names (Acme, east).

const { Info, cancel } = vi.hoisted(() => ({
  Info: vi.fn(),
  cancel: vi.fn(async () => undefined),
}));
vi.mock('@omniviewdev/runtime/api', () => ({ GraphQueryClient: { Info } }));

beforeEach(() => {
  Info.mockReset();
  cancel.mockClear();
});

const info = (
  connected: boolean,
  ...states: ReadonlyArray<GraphHistoryRecordedType['state']>
): GraphHistoryInfo => ({
  available: true,
  usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' },
  size: { usedBytes: 0, capBytes: 0, overCap: false },
  historyStart: '1700000000000000',
  settings: [],
  neighbourhoodDepth: 2,
  skipped: [],
  recording: {
    connected,
    environment: true,
    unrecordedRelationships: [],
    types: states.map((state, index) => ({
      type: `acme::Kind${String(index)}`,
      state,
      partial: false,
    })),
  },
});

describe('nothingRecorded', () => {
  it.each([
    ['no access when every kind is stopped', info(true, 'stopped', 'stopped'), 'noAccess'],
    [
      'no access when the kinds are stopped or listed only in part',
      info(true, 'stopped', 'incomplete'),
      'noAccess',
    ],
    [
      'can’t record when the host will not record any kind',
      info(true, 'noEnvironment', 'overLimit', 'unsupportedScope'),
      'cannotRecord',
    ],
    [
      'can’t record when only some of the kinds are unreadable',
      info(true, 'stopped', 'noEnvironment'),
      'cannotRecord',
    ],
    ['nothing when a kind is recorded', info(true, 'recording', 'stopped'), undefined],
    ['nothing when a kind is being listed', info(true, 'starting', 'stopped'), undefined],
    [
      'nothing when a kind is listed again after a wait',
      info(true, 'interrupted', 'noEnvironment'),
      undefined,
    ],
    ['nothing while the connection is not connected', info(false, 'stopped'), undefined],
    ['nothing while the host plans no kind', info(true), undefined],
    [
      'nothing when the history is not available',
      { ...info(true, 'stopped'), available: false },
      undefined,
    ],
  ])('is %s', (_name, answer, expected) => {
    expect(nothingRecorded(answer)).toBe(expected);
  });
});

describe('hostAccess', () => {
  it('asks the host about the connection of the plugin, and cancels the call when the signal aborts', () => {
    Info.mockReturnValue(Object.assign(new Promise<GraphHistoryInfo>(() => undefined), { cancel }));
    const controller = new AbortController();
    void hostAccess('acme', 'east', controller.signal);

    expect(Info).toHaveBeenCalledExactlyOnceWith({
      pluginID: 'acme',
      route: { connection: 'east' },
    });
    expect(cancel).not.toHaveBeenCalled();
    controller.abort();

    expect(cancel).toHaveBeenCalledTimes(1);
  });

  it('cancels at once a call made after the signal aborted', () => {
    Info.mockReturnValue(Object.assign(new Promise<GraphHistoryInfo>(() => undefined), { cancel }));
    const aborted = new AbortController();
    aborted.abort();
    void hostAccess('acme', 'east', aborted.signal);

    expect(cancel).toHaveBeenCalledTimes(1);
  });

  it('cancels nothing that was answered before the signal aborted', async () => {
    const answered = info(true, 'recording');
    Info.mockReturnValue(Object.assign(Promise.resolve(answered), { cancel }));
    const live = new AbortController();

    await expect(hostAccess('acme', 'east', live.signal)).resolves.toBe(answered);
    live.abort();

    expect(cancel).not.toHaveBeenCalled();
  });
});
