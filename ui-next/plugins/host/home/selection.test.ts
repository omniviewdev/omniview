import { act, renderHook } from '@testing-library/react';
import { expect, it } from 'vitest';
import type { FrameV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { createTabsStore } from '../../../shell';
import { LIMITS } from '../../../shell/core/tabs';
import { pageMemoryOf } from '../../../shell/pageMemory';
import { acme } from '../../testing';
import { createContributions } from '../context/contributions';
import { Published } from '../context/published';
import type { PluginEntry } from '../../loader/pluginStore';
import { useSelected } from './selection';

const entries: readonly PluginEntry[] = [
  { id: 'acme', name: 'Acme', phase: 'ready', contribution: acme() },
];

it('are the ticks that were last on screen, or none where the tab cannot hold as many', () => {
  const tabs = createTabsStore({
    contributions: createContributions({
      plugins: { getSnapshot: () => entries, subscribe: () => () => undefined },
      frames: new Published<FrameV1>(),
    }),
  });
  const opened = tabs.open(
    { route: { plugin: 'acme', contribution: 'widgets', params: {} } },
    { how: 'new', source: 'test' },
  );
  if (opened.status !== 'done') {
    throw new Error(opened.status);
  }

  const memory = pageMemoryOf(tabs, opened.id, () => true);
  const home = () => renderHook(() => useSelected(memory)).result;
  const ids = Array.from({ length: 900 }, (_, at) => `["acme","connection-${String(at)}"]`);
  const few = ids.slice(0, 100);
  const first = home();
  act(() => {
    first.current[1](few, true);
  });
  expect([...home().current[0]]).toEqual(few);
  act(() => {
    first.current[1](ids.slice(100), true);
  });
  act(() => {
    first.current[1](few, false);
  });
  expect(JSON.stringify([...first.current[0]]).length).toBeGreaterThan(LIMITS.pageStateBytes);
  expect(first.current[0].size).toBe(800);
  expect(home().current[0].size, 'not the hundred that were taken back').toBe(0);
});
