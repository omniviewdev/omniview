import { describe, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../shell';
import { createTabNavigation } from './useViewNavigation';

const tab = { id: 't1', location: {}, flags: { unsaved: true }, face: { title: 'web' } };
const tabs = { getSnapshot: () => ({ tabs: { t1: tab } }) } as unknown as TabsStore;

describe('closing a tab with unsaved changes where the app has a question window', () => {
  it.each([[true, 1], [false, 0]])('asks there, not over the page, and closes only on a yes (%s)', async (yes, closes) => {
    const app = vi.fn(async () => yes);
    const navigation = createTabNavigation(tabs, app);
    const run = vi.fn();
    const declined = vi.fn();
    navigation.ask({ status: 'confirm', action: 'close', tabs: ['t1'] }, run, declined);
    expect(navigation.getSnapshot()).toBeNull();
    await Promise.resolve();
    await Promise.resolve();
    expect(app).toHaveBeenCalledWith([{ id: 't1', title: 'web' }]);
    expect(run).toHaveBeenCalledTimes(closes);
    expect(declined).toHaveBeenCalledTimes(1 - closes);
  });

  it('asks over the page about leaving a page, and with no question window about everything', () => {
    for (const [action, app] of [['navigate', vi.fn(async () => true)], ['close', undefined]] as const) {
      const navigation = createTabNavigation(tabs, app);
      navigation.ask({ status: 'confirm', action, tabs: ['t1'] }, vi.fn());
      expect(navigation.getSnapshot()).not.toBeNull();
    }
  });
});
