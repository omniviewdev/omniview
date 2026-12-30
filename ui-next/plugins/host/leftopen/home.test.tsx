import { MenuHost } from '@omniviewdev/kit';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createLeftOpen, type LeftOpenApi } from './model';
import type { LeftOpenEntry } from '../../../shell/activity/leftopen/types';
import type { PluginSource } from '../../loader/pluginSource';
import { HomeContent } from '../home/homePage';
import { createHostProblems } from '../problems/store';
import { fakeProblemsService } from '../problems/testing';

// What a person sees on Home of what they left open.

afterEach(cleanup);

const PLUGINS: PluginSource = { getSnapshot: () => NONE, subscribe: () => () => undefined };
const NONE: ReturnType<PluginSource['getSnapshot']> = [];
const reference = {
  address: { provider: 'acme', authority: 'a', type: 'tasks', id: 'nightly', scope: [] },
};

const entry = (id: string, hoursAgo: number, over: Partial<LeftOpenEntry> = {}): LeftOpenEntry => ({
  id,
  state: 'open',
  since: new Date().toISOString(),
  at: new Date(Date.now() - hoursAgo * 3_600_000).toISOString(),
  who: { kind: 'person', label: 'You' },
  plugin: 'acme',
  connection: { id: 'c', name: 'prod-eu' },
  action: { id: 'hold', label: 'Pause' },
  reverse: { id: 'release', label: 'Resume' },
  object: { type: 'tasks', scope: [], name: `task ${id}` },
  runId: 'r',
  target: { reference, route: { connection: 'c' } },
  ...over,
});

const RESOLVED = {
  row: {
    id: 'x',
    source: 'alerts',
    key: 'x',
    severity: 'error',
    label: 'L',
    title: 'T',
    sourceName: 'a',
    targetName: 't',
    subject: { kind: 'plugin', plugin: 'a' },
    firstSeen: '2026-12-25T10:00:00Z',
    lastSeen: '',
    count: 1,
    state: '',
  },
  at: '2026-12-25T10:05:00Z',
  times: 1,
};

function world(initial: readonly LeftOpenEntry[]) {
  let held = initial;
  let changed = (): void => undefined;
  const api: LeftOpenApi = {
    list: async () => ({ entries: held, dropped: 0, unsaved: false }),
    dismiss: async (id) => {
      held = held.filter((one) => one.id !== id);
    },
    subscribe: (listener) => {
      changed = listener;
      return () => undefined;
    },
  };
  const list = createLeftOpen({ api, fail: vi.fn() });
  const service = fakeProblemsService();
  const host = createHostProblems(
    service.api,
    (plugin) => plugin,
    (_plugin, connection) => connection,
  );
  host.attach();
  const showActivity = vi.fn();
  const home = (
    <MenuHost>
      <HomeContent
        plugins={PLUGINS}
        connections={undefined}
        empty={false}
        onOpenPlugin={vi.fn()}
        problems={{ host, open: vi.fn(), showProblems: vi.fn(), leftOpen: { list, showActivity } }}
      />
    </MenuHost>
  );
  const { unmount } = render(home);
  return {
    list,
    service,
    showActivity,
    view: { unmount, again: () => render(home) },
    set: (next: readonly LeftOpenEntry[]) => {
      held = next;
      changed();
    },
  };
}

const card = async () => screen.findByRole('region', { name: 'Left open' });
const settled = async () =>
  new Promise((done) => {
    setTimeout(done, 20);
  });

describe('what was left open, on Home', () => {
  it('draws nothing while nothing is open, and leaves when the last one closes', async () => {
    const { set } = world([]);
    await settled();
    expect(screen.queryByRole('region', { name: 'Left open' })).toBeNull();
    set([entry('a', 1)]);
    await card();
    set([]);
    await vi.waitFor(() => {
      expect(screen.queryByRole('region', { name: 'Left open' })).toBeNull();
    });
  });

  it('counts all, lists the five oldest with the oldest first, and leads to the rest in Activity', async () => {
    const user = userEvent.setup();
    const { list, showActivity } = world(
      [1, 7, 3, 6, 2, 5, 4].map((hours) => entry(String(hours), hours)),
    );
    const region = within(await card());
    expect((await card()).textContent).toMatch(/^Left open\s*7/);
    expect(
      region.getAllByRole('listitem').map((row) => /task \d/.exec(row.textContent ?? '')?.[0]),
    ).toEqual(['task 7', 'task 6', 'task 5', 'task 4', 'task 3']);
    await user.click(region.getByRole('button', { name: 'Show all' }));
    expect(list.isChosen()).toBe(true);
    expect(showActivity).toHaveBeenCalledOnce();
  });

  it('counts what is not read or not known, and offers no run where none is possible', async () => {
    world([
      entry('a', 1, { state: 'not_read', target: undefined }),
      entry('b', 2, { state: 'not_known', target: undefined }),
    ]);
    const region = within(await card());
    expect((await card()).textContent).toMatch(/^Left open\s*2/);
    expect((await card()).textContent).toContain('Not read since');
    expect((await card()).textContent).toContain('Not known');
    expect(region.queryByRole('button', { name: 'Resume' })).toBeNull();
    expect((await card()).textContent).not.toContain('Undo');
  });

  it('dismisses a row by one press', async () => {
    const user = userEvent.setup();
    world([entry('a', 2), entry('b', 1)]);
    await user.click((await screen.findAllByRole('button', { name: /^Dismiss/ }))[0]);
    await vi.waitFor(() => {
      expect(screen.getAllByRole('listitem')).toHaveLength(1);
    });
  });

  it('stands above what resolved', async () => {
    const { service } = world([entry('a', 1)]);
    service.resolves({ rows: [RESOLVED] });
    const resolved = await screen.findByRole('region', { name: 'Resolved' });
    expect(
      (await card()).compareDocumentPosition(resolved) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it('asks what the person may do with the rows it draws, and with no other', async () => {
    const { list } = world([1, 7, 3, 6, 2, 5, 4].map((hours) => entry(String(hours), hours)));
    const looked = new Set<string>();
    const look = list.look;
    vi.spyOn(list, 'look').mockImplementation((id) => {
      looked.add(id);
      return look(id);
    });
    await card();
    await vi.waitFor(() => {
      expect([...looked].sort()).toEqual(['3', '4', '5', '6', '7']);
    });
  });

  it('leaves the keys on the next row after a row is dismissed', async () => {
    const user = userEvent.setup();
    world([entry('a', 3), entry('b', 2), entry('c', 1)]);
    const dismiss = await screen.findByRole('button', { name: 'Dismiss Pause task a' });
    dismiss.focus();
    await user.keyboard('{Enter}');
    await vi.waitFor(() => {
      expect(document.activeElement).toBe(
        screen.getByRole('button', { name: 'Dismiss Pause task b' }),
      );
    });
  });
});

describe('where the keys are when a row goes', () => {
  const other = (): HTMLInputElement => {
    const field = document.body.appendChild(document.createElement('input'));
    field.focus();
    return field;
  };

  afterEach(() => {
    document.body.querySelectorAll(':scope > input').forEach((field) => {
      field.remove();
    });
  });

  it('stays in another field when a dismiss is answered only then', async () => {
    const user = userEvent.setup();
    const { list, set } = world([entry('a', 3), entry('b', 2)]);
    vi.spyOn(list, 'dismiss').mockImplementation(async () => new Promise(() => undefined));
    (await screen.findByRole('button', { name: 'Dismiss Pause task a' })).focus();
    await user.keyboard('{Enter}');
    const field = other();
    set([entry('b', 2)]);
    await vi.waitFor(() => {
      expect(screen.getAllByRole('listitem')).toHaveLength(1);
    });
    expect(document.activeElement).toBe(field);
  });

  it('never goes to another Dismiss after a dismiss that failed', async () => {
    const user = userEvent.setup();
    const { list, set } = world([entry('a', 3), entry('b', 2)]);
    vi.spyOn(list, 'dismiss').mockImplementation(async () => false);
    (await screen.findByRole('button', { name: 'Dismiss Pause task a' })).focus();
    await user.keyboard('{Enter}');
    await settled();
    set([entry('b', 2)]);
    await vi.waitFor(() => {
      expect(screen.getAllByRole('listitem')).toHaveLength(1);
    });
    expect(document.activeElement).not.toBe(
      screen.getByRole('button', { name: 'Dismiss Pause task b' }),
    );
  });

  it('goes to the next row when the row with the keys goes by itself, as after it was run', async () => {
    const { set } = world([entry('a', 3), entry('b', 2)]);
    (await screen.findByRole('button', { name: 'task a' })).focus();
    set([entry('b', 2)]);
    await vi.waitFor(() => {
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'task b' }));
    });
  });

  it('stays on Home when the last row goes', async () => {
    const user = userEvent.setup();
    world([entry('a', 3)]);
    (await screen.findByRole('button', { name: 'Dismiss Pause task a' })).focus();
    await user.keyboard('{Enter}');
    await vi.waitFor(() => {
      expect(screen.queryByRole('region', { name: 'Left open' })).toBeNull();
    });
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1, name: 'Home' }));
  });
});

describe('where the cards stand', () => {
  const cards = () =>
    screen
      .getAllByRole('region')
      .map((one) => one.getAttribute('aria-label'))
      .filter((name) => name === 'Left open' || name === 'Resolved');

  it('puts what is left open under what resolved, where that is drawn already', async () => {
    const { service, set } = world([]);
    service.resolves({ rows: [RESOLVED] });
    await screen.findByRole('region', { name: 'Resolved' });
    set([entry('a', 1)]);
    await card();
    expect(cards()).toEqual(['Resolved', 'Left open']);
  });

  it('puts what resolved under what is left open, where that is drawn already, and where both are known', async () => {
    const { list, service, view } = world([entry('a', 1)]);
    await card();
    service.resolves({ rows: [RESOLVED] });
    await screen.findByRole('region', { name: 'Resolved' });
    expect(cards()).toEqual(['Left open', 'Resolved']);
    expect(list.getSnapshot()).toHaveLength(1);

    view.unmount();
    view.again();
    await card();
    await screen.findByRole('region', { name: 'Resolved' });
    expect(cards()).toEqual(['Left open', 'Resolved']);
  });

  it('keeps the place of the card that stays, and puts the one that comes back under it', async () => {
    const { service, set } = world([]);
    const stands = async (...names: readonly string[]) => {
      await vi.waitFor(() => {
        expect(cards()).toEqual(names);
      });
    };
    service.resolves({ rows: [RESOLVED] });
    await stands('Resolved');
    set([entry('a', 1)]);
    await stands('Resolved', 'Left open');
    service.resolves({ rows: [] });
    await stands('Left open');
    service.resolves({ rows: [RESOLVED] });
    await stands('Left open', 'Resolved');
    set([]);
    await stands('Resolved');
    set([entry('a', 1)]);
    await stands('Resolved', 'Left open');
  });
});
