import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  createColumnLayouts,
  FIRST_READ_MS,
  LAYOUT_LIMIT,
  MAX_COLUMNS,
  MAX_ID,
  SAVE_DELAY_MS,
  type ColumnLayouts,
} from '../../../page/columnLayout';
import { createHostDocument, type HostDocumentClient } from '../../../shell/settings/hostDocument';
import { LAYOUT_DOCUMENT } from '../../../shell/settings/layoutReset';
import { EMPTY_DOCUMENT, memoryLayoutHost, REFUSED, type MemoryLayoutHost } from './testing';

// Two windows over ONE settings service, as two windows of the host are: the layout store of each over the host's document, the document written as the host's guard takes it (the revision after the one that was read, at most 256 KiB).
// The host's `settings/changed` is what tells the other window; nothing here reloads a window.

const WIDGETS = 'type:acme/res:/widgets';
const FIRST = {
  version: 1,
  revision: 0,
  lists: {
    [`acme/${WIDGETS}`]: {
      columns: [
        { id: 'name' },
        { id: 'age', hidden: true },
        { id: 'status', width: 140 },
        { id: 'ghost' },
      ],
    },
  },
  details: {},
  chrome: {},
  panelsOpen: ['logs'],
};

type Window = { readonly layouts: ColumnLayouts; readonly report: ReturnType<typeof vi.fn> };

function windowOn(host: MemoryLayoutHost, client: HostDocumentClient = host.client()): Window {
  const report = vi.fn();
  const layouts = createColumnLayouts({
    backend: createHostDocument(client, LAYOUT_DOCUMENT),
    lifecycle: { onHide: () => () => undefined },
    report,
  });
  layouts.activate();
  return { layouts, report };
}

const settle = async (ms = 0): Promise<void> => {
  await vi.advanceTimersByTimeAsync(ms);
};

/** Both windows read the document, and the first frame's wait is over. */
async function twoWindows(initial?: unknown) {
  const host = memoryLayoutHost(initial);
  const one = windowOn(host);
  const two = windowOn(host);
  await settle();
  return { host, one, two };
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('two windows over one settings service', () => {
  it('shows a choice made in one in the other, with no reload: order, visibility and width', async () => {
    const { host, one, two } = await twoWindows(FIRST);
    expect(two.layouts.of('acme').snapshot(WIDGETS).layout).toEqual({
      order: ['name', 'age', 'status', 'ghost'],
      hidden: ['age'],
      widths: { status: 140 },
    });
    one.layouts.of('acme').writer(WIDGETS)({
      order: ['status', 'name', 'age', 'ghost'],
      hidden: ['name'],
      widths: { status: 200, name: 90 },
    });
    await settle(SAVE_DELAY_MS);
    expect(host.commits).toHaveLength(1);
    expect(two.layouts.of('acme').snapshot(WIDGETS).layout).toEqual({
      order: ['status', 'name', 'age', 'ghost'],
      hidden: ['name'],
      widths: { status: 200, name: 90 },
    });
    expect(one.layouts.of('acme').snapshot(WIDGETS)).toEqual(
      two.layouts.of('acme').snapshot(WIDGETS),
    );
  });

  it('follows the layout category and no other: a commit that wrote to other settings is no reason to read the document again', async () => {
    const { host, one, two } = await twoWindows(FIRST);
    const reads = host.reads();
    host.elsewhere(['developer']);
    host.elsewhere(['terminal', 'appearance']);
    host.elsewhere([]);
    await settle();
    expect(host.reads()).toBe(reads);
    host.remote({ ...FIRST, lists: { 'acme/page:other': { columns: [{ id: 'status' }] } } });
    await settle();
    expect(host.reads()).toBe(reads + 2);
    expect(one.layouts.of('acme').snapshot('page:other').layout).toEqual({ order: ['status'] });
    expect(two.layouts.of('acme').snapshot('page:other').layout).toEqual({ order: ['status'] });
  });

  it('writes the revision after the one it read, and the echo of its own write makes no second commit', async () => {
    const { host, one } = await twoWindows(FIRST);
    one.layouts.of('acme').writer(WIDGETS)({ order: ['name'] });
    await settle(SAVE_DELAY_MS);
    await settle(SAVE_DELAY_MS);
    expect(host.commits).toHaveLength(1);
    expect(host.commits[0]).toMatchObject({ version: 1, revision: 1 });
    expect(host.attempts()).toBe(1);
  });

  it('writes a burst of choices once, and keeps what it does not own: ids nothing offers, members and scopes of others', async () => {
    const { host, one } = await twoWindows(FIRST);
    one.layouts.of('acme').writer(WIDGETS)({ order: ['status', 'name'], hidden: ['name'] });
    one.layouts.of('acme').writer('page:other')({ order: ['x'] });
    one.layouts.detailsOf('acme').writer(WIDGETS)({
      tabs: [{ id: 'events' }, { id: 'logs', hidden: true }],
      sections: [],
      panels: [],
    });
    one.layouts.chrome.writer()({ statusBar: [{ id: 'clock', hidden: true }], topBar: [] });
    await settle(SAVE_DELAY_MS);
    expect(host.commits).toEqual([
      {
        version: 1,
        revision: 1,
        lists: {
          [`acme/${WIDGETS}`]: { columns: [{ id: 'status' }, { id: 'name', hidden: true }] },
          'acme/page:other': { columns: [{ id: 'x' }] },
        },
        details: {
          [`acme/${WIDGETS}`]: { tabs: [{ id: 'events' }, { id: 'logs', hidden: true }] },
        },
        chrome: { statusBar: [{ id: 'clock', hidden: true }] },
        panelsOpen: ['logs'],
      },
    ]);
  });

  it('re-applies a write that lost to the other window on what is there: both choices are kept', async () => {
    const { host, one, two } = await twoWindows(FIRST);
    host.mute();
    one.layouts.of('acme').writer('page:one')({ order: ['a'] });
    await settle(SAVE_DELAY_MS);
    // The second window has not been told: it writes on the revision it read, which the host refuses, then reads again and writes what it chose on what is there.
    two.layouts.of('acme').writer('page:two')({ order: ['b'] });
    await settle(SAVE_DELAY_MS);
    host.release();
    await settle();
    expect(host.attempts()).toBe(3);
    expect(host.document()).toMatchObject({
      revision: 2,
      lists: {
        [`acme/${WIDGETS}`]: FIRST.lists[`acme/${WIDGETS}`],
        'acme/page:one': { columns: [{ id: 'a' }] },
        'acme/page:two': { columns: [{ id: 'b' }] },
      },
    });
    expect(one.layouts.of('acme').snapshot('page:two').layout).toEqual({ order: ['b'] });
    expect(two.layouts.of('acme').snapshot('page:one').layout).toEqual({ order: ['a'] });
    expect(two.report).not.toHaveBeenCalled();
  });

  it('reads a refusal that changes nothing as a failure of the write, says so once, and writes it again with the next change', async () => {
    const { host, one } = await twoWindows(FIRST);
    host.fail(2);
    one.layouts.of('acme').writer('page:one')({ order: ['a'] });
    await settle(SAVE_DELAY_MS);
    expect(host.commits).toEqual([]);
    expect(one.report).toHaveBeenCalledTimes(1);
    expect(one.report).toHaveBeenCalledWith(
      'The layout choices could not be saved; they stay in this window and are tried again with the next change',
      expect.any(Error),
    );
    // The choice is still shown, and the next change writes both.
    expect(one.layouts.of('acme').snapshot('page:one').layout).toEqual({ order: ['a'] });
    one.layouts.of('acme').writer('page:two')({ order: ['b'] });
    await settle(SAVE_DELAY_MS);
    expect(host.document()).toMatchObject({
      revision: 1,
      lists: {
        'acme/page:one': { columns: [{ id: 'a' }] },
        'acme/page:two': { columns: [{ id: 'b' }] },
      },
    });
  });

  it('refuses a document over 256 KiB with the sentence the chooser always had, keeps the one the host holds, and goes on writing smaller ones', async () => {
    const { host, one } = await twoWindows(FIRST);
    const wide = (letter: string) => ({
      order: Array.from(
        { length: MAX_COLUMNS },
        (_, index) => `${letter.repeat(MAX_ID - 4)}${String(index).padStart(4, '0')}`,
      ),
    });
    one.layouts.of('acme').writer('page:one')(wide('a'));
    await settle(SAVE_DELAY_MS);
    expect(host.commits).toHaveLength(1);
    // About 135 KiB for one list: two of them are over the limit.
    one.layouts.of('acme').writer('page:two')(wide('b'));
    await settle(SAVE_DELAY_MS);
    expect(one.report).toHaveBeenCalledWith(
      'The layout choices do not fit in what the host keeps for them, so the last change was not saved',
      undefined,
    );
    expect(host.commits).toHaveLength(1);
    expect(JSON.stringify(host.document()).length).toBeLessThan(LAYOUT_LIMIT);
    expect(one.layouts.of('acme').snapshot('page:two').layout).toBeUndefined();
    one.layouts.of('acme').writer('page:three')({ order: ['c'] });
    await settle(SAVE_DELAY_MS);
    expect(host.commits).toHaveLength(2);
  });

  it('removes a scope with a reset: the layout that says nothing is no entry, and the other scopes stay', async () => {
    const { host, one, two } = await twoWindows({
      ...FIRST,
      lists: { ...FIRST.lists, 'acme/page:other': { columns: [{ id: 'x' }] } },
    });
    one.layouts.of('acme').writer(WIDGETS)({});
    await settle(SAVE_DELAY_MS);
    expect(host.document()).toMatchObject({
      revision: 1,
      lists: { 'acme/page:other': { columns: [{ id: 'x' }] } },
    });
    expect(host.document()).not.toMatchObject({
      lists: { [`acme/${WIDGETS}`]: expect.anything() as unknown },
    });
    expect(two.layouts.of('acme').snapshot(WIDGETS).layout).toBeUndefined();
    expect(two.layouts.of('acme').snapshot('page:other').layout).toEqual({ order: ['x'] });
  });

  it("keeps a plugin's view to its own keys: it reads none of another plugin's and files what it writes under its own name", async () => {
    const { host, one } = await twoWindows(FIRST);
    expect(one.layouts.of('bolt').snapshot(WIDGETS).layout).toBeUndefined();
    one.layouts.of('bolt').writer(WIDGETS)({ order: ['id'] });
    // An owner that is a path into another's keys reaches none of them, and writes nothing.
    one.layouts.of('acme/type:acme').writer('res:/widgets')({ order: ['hijack'] });
    expect(one.layouts.of('acme/type:acme').snapshot('res:/widgets').layout).toBeUndefined();
    await settle(SAVE_DELAY_MS);
    expect(host.commits).toHaveLength(1);
    expect(host.document()).toMatchObject({
      lists: {
        [`acme/${WIDGETS}`]: FIRST.lists[`acme/${WIDGETS}`],
        [`bolt/${WIDGETS}`]: { columns: [{ id: 'id' }] },
      },
    });
    expect(JSON.stringify(host.document())).not.toContain('hijack');
  });

  it('waits for the first read, no longer than FIRST_READ_MS, and applies a late answer once', async () => {
    const host = memoryLayoutHost(FIRST);
    const real = host.client();
    const { promise: answer, resolve: release } = Promise.withResolvers<void>();
    const late: HostDocumentClient = {
      ...real,
      snapshot: async () => {
        await answer;
        return real.snapshot();
      },
    };
    const { layouts } = windowOn(host, late);
    expect(layouts.of('acme').waiting()).toBe(true);
    await settle(FIRST_READ_MS);
    expect(layouts.of('acme').waiting()).toBe(false);
    expect(layouts.of('acme').snapshot(WIDGETS)).toEqual({ layout: undefined, writable: false });
    release();
    await settle();
    expect(layouts.of('acme').snapshot(WIDGETS).writable).toBe(true);
    expect(layouts.of('acme').snapshot(WIDGETS).layout?.order).toEqual([
      'name',
      'age',
      'status',
      'ghost',
    ]);
  });

  it('is unreadable, and writes nothing, when the host holds no layout setting or holds a document of a later version', async () => {
    const later = await twoWindows({ version: 2, revision: 5, lists: {} });
    expect(later.one.layouts.of('acme').unreadable()).toBe(true);
    later.one.layouts.of('acme').writer(WIDGETS)({ order: ['name'] });
    await settle(SAVE_DELAY_MS);
    expect(later.host.attempts()).toBe(0);

    const host = memoryLayoutHost();
    const missing: HostDocumentClient = {
      ...host.client(),
      snapshot: async () => ({ categories: {} }),
    };
    const without = windowOn(host, missing);
    await settle(FIRST_READ_MS);
    expect(without.layouts.of('acme').unreadable()).toBe(true);
    expect(without.layouts.of('acme').snapshot(WIDGETS).writable).toBe(false);
  });

  it("says what the host's guard refused in words that carry no code: a different revision is another window's write, the same one is a failure", () => {
    expect(REFUSED).toBe('Settings could not be saved. Check the values and try again.');
    expect(JSON.parse(EMPTY_DOCUMENT)).toMatchObject({ version: 1, revision: 0 });
  });
});
