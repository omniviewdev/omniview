import { beforeEach, expect, it, vi } from 'vitest';
import { putAway } from '../plugins/host/home/putAway';
import { readPanelStarts, starting, stuck } from '../plugins/host/pages/panelStarts';
import { readUsed, writeUsed } from './data-sources-page/used';
import type * as OwnKey from './ownKey';
import { keyIn, startFromShared } from './ownKey';

vi.mock('./ownKey', async (original) => {
  const real = await original<typeof OwnKey>();
  return { ...real, ownKey: real.keyIn('nightly') };
});

const storage = window.localStorage;
const start = (channel = 'nightly'): void => {
  startFromShared(channel, storage);
};
const stable = (): Record<string, string> =>
  Object.fromEntries(Object.entries({ ...storage }).filter(([key]) => key.startsWith('ov.')));

beforeEach(() => {
  storage.clear();
  storage.setItem('ov.home.away', '[["a","wrong"]]');
  storage.setItem('ov.sources.used:found', 'source');
  storage.setItem('ov.panel.starting:one', '1');
});

it('keeps the names and the contents of the stable app, and of a build that says no channel', () => {
  const before = { ...storage };
  for (const channel of ['stable', '']) {
    expect(keyIn(channel)('ov.home.away')).toBe('ov.home.away');
    start(channel);
  }
  expect({ ...storage }).toEqual(before);
});

it('starts another channel from what was shared, but not from the panels that were starting', () => {
  start();
  readPanelStarts();
  expect(putAway.getSnapshot().get('a')).toBe('wrong');
  expect(readUsed().get('found')).toBe('source');
  expect(stuck('one')).toBe(false);
});

it('writes nothing where the stable app reads', () => {
  const before = stable();
  start();
  starting('two', true);
  writeUsed('other', 'source');
  writeUsed('found', undefined);
  putAway.add([{ of: 'b', as: 'wrong' }], () => true);
  expect(stable()).toEqual(before);
  readPanelStarts();
  expect(stuck('two')).toBe(true);
});

it('takes from the shared names once: what the channel forgot stays forgotten', () => {
  start();
  writeUsed('found', undefined);
  storage.setItem('ov.sources.used:later', 'of the stable app');
  start();
  expect(readUsed().size).toBe(0);
});

it('takes nothing over what the channel has written, when a start was cut off', () => {
  storage.setItem('nightly/ov.home.away', '[["mine","wrong"]]');
  start();
  expect([...putAway.getSnapshot().keys()]).toEqual(['mine']);
});
