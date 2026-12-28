import { describe, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../../shell';
import { createTabNavigation } from './useViewNavigation';

const tab = { id: 't1', location: {}, flags: { unsaved: true }, face: { title: 'web' } };
const tabs = { getSnapshot: () => ({ tabs: { t1: tab } }) } as unknown as TabsStore;

describe('closing a tab with unsaved changes where the app has a question window', () => {
  it.each([
    [true, 1],
    [false, 0],
  ])('asks there, not over the page, and closes only on a yes (%s)', async (yes, closes) => {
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
    for (const [action, app] of [
      ['navigate', vi.fn(async () => true)],
      ['close', undefined],
    ] as const) {
      const navigation = createTabNavigation(tabs, app);
      navigation.ask({ status: 'confirm', action, tabs: ['t1'] }, vi.fn());
      expect(navigation.getSnapshot()).not.toBeNull();
    }
  });
});

describe('while a save of the tab is on its way', () => {
  it('says so over the page, for a close too, and takes the question back when the last save lands', () => {
    const app = vi.fn(async () => true);
    const navigation = createTabNavigation(tabs, app);
    const first = navigation.writing('t1');
    const second = navigation.writing('t1');
    const run = vi.fn();
    const declined = vi.fn();
    navigation.ask({ status: 'confirm', action: 'close', tabs: ['t1'] }, run, declined);
    expect(app).not.toHaveBeenCalled();
    expect(navigation.getSnapshot()).toMatchObject({ saving: true });
    first();
    first();
    expect(navigation.getSnapshot()).not.toBeNull();
    second();
    expect(navigation.getSnapshot()).toBeNull();
    expect(declined).toHaveBeenCalledOnce();
    expect(run).not.toHaveBeenCalled();
    navigation.ask({ status: 'confirm', action: 'navigate', tabs: ['t1'] }, run);
    expect(navigation.getSnapshot()).toMatchObject({ saving: false });
  });
});

const two = {
  t1: tab,
  t2: { id: 't2', location: {}, flags: { unsaved: true }, face: { title: 'db' } },
};
const both = { getSnapshot: () => ({ tabs: two }) } as unknown as TabsStore;

describe("while the app's question about a close is open", () => {
  it('keeps it: a further close, of this tab or another, only brings it to the front and is declined, and the yes still closes what was asked', async () => {
    const answer = Promise.withResolvers<boolean>();
    const app = vi.fn().mockReturnValueOnce(answer.promise).mockResolvedValue(false);
    const navigation = createTabNavigation(both, app);
    const first = vi.fn();
    const again = vi.fn();
    const declined = vi.fn();
    navigation.ask({ status: 'confirm', action: 'close', tabs: ['t1'] }, first);
    navigation.ask({ status: 'confirm', action: 'close', tabs: ['t1'] }, again, declined);
    navigation.ask({ status: 'confirm', action: 'close', tabs: ['t2'] }, again, declined);
    navigation.ask({ status: 'confirm', action: 'navigate', tabs: ['t2'] }, again, declined);
    // Each further request asks the host for the question that is open, which brings its window to the front; no page dialog is drawn.
    expect(app.mock.calls.map(([tabs]) => tabs)).toEqual(
      Array.from({ length: 4 }, () => [{ id: 't1', title: 'web' }]),
    );
    expect(declined).toHaveBeenCalledTimes(3);
    expect(navigation.getSnapshot()).toBeNull();
    answer.resolve(true);
    await answer.promise;
    await Promise.resolve();
    expect(first).toHaveBeenCalledTimes(1);
    expect(again).not.toHaveBeenCalled();
  });

  it('asks over the page where the question window could not be opened', async () => {
    const app = vi.fn().mockRejectedValue(new Error('unavailable'));
    const navigation = createTabNavigation(tabs, app);
    const run = vi.fn();
    const declined = vi.fn();
    navigation.ask({ status: 'confirm', action: 'close', tabs: ['t1'] }, run, declined);
    await vi.waitFor(() => {
      expect(navigation.getSnapshot()).not.toBeNull();
    });
    expect(declined).not.toHaveBeenCalled();
    navigation.getSnapshot()?.accept();
    expect(run).toHaveBeenCalledTimes(1);
  });
});
