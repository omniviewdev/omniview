// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { connection, createTwin, fakeConnections, filled } from '../credentials-page/testing';
import { createDataSourcesPage } from './DataSourcesPage';
import { createReader } from './reader';
import { source, tabStrip, world, type World } from './testing';
import type { Binding, CatalogSignal } from './types';

// The page where there are many connections and the host is slow: what is known is shown at once, what is read is read a few at a time, and nothing moves the person.

beforeAll(() => {
  const dialog = HTMLDialogElement.prototype as unknown as {
    showModal?: () => void;
    close?: () => void;
  };
  dialog.showModal ??= function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };

  dialog.close ??= function close(this: HTMLDialogElement) {
    this.removeAttribute('open');
  };
});

afterEach(cleanup);

const flush = async (turns = 60) => {
  await act(async () => {
    for (let turn = 0; turn < turns; turn += 1) {
      await Promise.resolve();
    }
  });
};

const BOUND: Binding = {
  provider: { pluginId: 'alpha', connection: 'default' },
  datasource: 'ds-1',
  values: [],
};
const CLAIM = { source: { datasourceUid: 'ds-1' }, kind: 'series' };
const SIGNAL: CatalogSignal = {
  id: 'cpu',
  display: 'CPU',
  ...CLAIM,
  provider: { pluginId: 'alpha', connectionId: 'default' },
  alternatives: [{ ...CLAIM, provider: { pluginId: 'beta', connectionId: 'b-1' } }],
};

const many = (count: number) =>
  Array.from({ length: count }, (_, at) =>
    connection('beta', `b-${String(at + 1)}`, `Cluster ${String(at + 1)}`),
  );

async function open(over: World = {}, listed = many(1)) {
  const made = world({ saved: [source('ds-1', 'Main')], ...over });
  const page = createDataSourcesPage({
    client: made.client,
    credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
    limit: () => () => undefined,
  });
  const connections = fakeConnections(listed);
  render(
    <page.Page
      {...({
        connections: { store: connections.source },
        tabs: tabStrip().tabs,
      } as unknown as Parameters<typeof page.Page>[0])}
    />,
  );
  await flush();
  return { ...made, connections };
}

const click = async (name: string | RegExp, scope: Pick<typeof screen, 'getByRole'> = screen) => {
  const pressed = scope.getByRole('button', { name });
  pressed.focus();
  fireEvent.click(pressed);
  await flush();
};

/** Catalogues that answer when they are let. */
function held() {
  let waiting: Array<() => void> = [];
  let holding = false;
  return {
    catalogue: async (): Promise<readonly CatalogSignal[]> => {
      if (holding) {
        await new Promise<void>((answer) => {
          waiting.push(answer);
        });
      }

      return [];
    },
    hold: () => {
      holding = true;
    },
    answer: async () => {
      holding = false;
      for (const answer of waiting) {
        answer();
      }

      waiting = [];
      await flush();
    },
  };
}

const busy = (status: number) =>
  new Error(
    JSON.stringify({
      type: 'about:blank',
      title: 'Busy',
      status,
      detail: 'The signal read exceeds a limit.',
    }),
  );

/** The host's catalogue: it holds so many at once, and refuses the rest. */
function host(room = 64) {
  let inside = 0;
  const seen = { peak: 0 };
  return {
    seen,
    catalogue: async (): Promise<readonly CatalogSignal[]> => {
      inside += 1;
      seen.peak = Math.max(seen.peak, inside);
      try {
        const over = inside > room;
        await Promise.resolve();
        await Promise.resolve();
        if (over) {
          throw busy(429);
        }

        return [SIGNAL];
      } finally {
        inside -= 1;
      }
    },
  };
}

const groups = () =>
  screen
    .getAllByRole('group')
    .filter((group) => group.getAttribute('aria-label')?.startsWith('Cluster '));
const named = () => groups().map((group) => group.getAttribute('aria-label'));

describe('many connections', () => {
  it('reads their catalogues a few at a time, so that the host refuses none', async () => {
    // A small host and as many more connections as it takes to pass it: a hundred rows are slow to search in jsdom, and a loaded machine then runs out of time.
    const one = host(16);
    await open({ catalogue: one.catalogue }, many(30));
    await click('Main');
    await flush(600);
    expect(screen.queryByText('The signal read exceeds a limit.')).toBeNull();
    expect(screen.getAllByRole('combobox', { name: /reads from$/ })).toHaveLength(30);
    expect(one.seen.peak).toBeLessThanOrEqual(8);
  });

  it('says what a connection reads through another one once that connects', async () => {
    let up = false;
    const { connections } = await open(
      {
        catalogue: async ({ connection: one }) =>
          one === 'b-1' && up ? [{ ...SIGNAL, alternatives: [] }] : [],
      },
      [...many(1), connection('beta', 'b-2', 'Cluster 2', 'disconnected')],
    );
    /** What the plugin of these connections is said to give, beside how many there are. */
    const given = () => screen.getByText(/^\d connections?$/).parentElement!.textContent;
    expect(given()).toBe('Beta2 connections');

    up = true;
    await act(async () => {
      connections.set(many(2));
    });
    await flush();
    expect(given()).toBe('Beta2 connectionsMetrics');
  });

  it('keeps no card of a connection that went while it was asked', async () => {
    const waiting: Array<() => void> = [];
    const made = world();
    const reader = createReader({
      ...made.client,
      settings: async () => {
        await new Promise<void>((answer) => {
          waiting.push(answer);
        });
        return undefined;
      },
    });
    const first = reader.load(many(2));
    await flush();
    const second = reader.load(many(1));
    await flush();
    for (const answer of waiting) {
      answer();
    }

    await Promise.all([first, second]);
    expect(
      [...reader.getSnapshot().kept.values()].map(({ keeper }) => keeper.target.connection),
    ).toEqual(['default', 'b-1']);
  });

  it('asks again for a catalogue that the host had no room for', async () => {
    let calls = 0;
    await open({
      catalogue: async () => {
        calls += 1;
        if (calls === 1) {
          throw busy(429);
        }

        return [SIGNAL];
      },
    });
    await click('Main');
    expect(screen.queryByText('The signal read exceeds a limit.')).toBeNull();
    expect(screen.getByRole('combobox', { name: 'Cluster 1 reads from' })).toBeTruthy();
  });

  it('reads the catalogue of a connection that was just changed before those that wait', async () => {
    const asked: string[] = [];
    const waiting: Array<() => void> = [];
    await open(
      {
        catalogue: async (about) => {
          asked.push(about.connection);
          await new Promise<void>((answer) => {
            waiting.push(answer);
          });
          return [];
        },
      },
      many(16),
    );
    await click('Main');
    const running = asked.length;
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Cluster 14' })).getByRole('checkbox'),
    );
    await flush();
    waiting.shift()!();
    await flush();
    expect(asked[running]).toBe('b-14');
  });

  it('shows who reads a source before any catalogue has answered', async () => {
    const slow = held();
    slow.hold();
    await open({ catalogue: slow.catalogue, bindings: { 'beta/b-1': [BOUND] } });
    await click('Main');
    const box = within(
      screen.getByRole('group', { name: 'Cluster 1' }),
    ).getByRole<HTMLInputElement>('checkbox');
    expect(box.checked).toBe(true);
    expect(box.getAttribute('aria-disabled')).not.toBe('true');
    expect(box.disabled).toBe(false);
  });

  it('puts the connections that use a source first, and lets one be found from twelve of them on', async () => {
    const { client } = await open(
      { bindings: { 'beta/b-9': [BOUND], 'beta/b-12': [BOUND] } },
      many(12),
    );
    await click('Main');
    expect(named().slice(0, 3)).toEqual(['Cluster 9', 'Cluster 12', 'Cluster 1']);
    // A tick moves no row: what is under the pointer stays there.
    fireEvent.click(within(screen.getByRole('group', { name: 'Cluster 5' })).getByRole('checkbox'));
    await flush();
    expect(client.addBinding).toHaveBeenCalled();
    expect(named().slice(0, 3)).toEqual(['Cluster 9', 'Cluster 12', 'Cluster 1']);
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search connections' }), {
      target: { value: 'ter 1' },
    });
    expect(named()).toEqual(['Cluster 12', 'Cluster 1', 'Cluster 10', 'Cluster 11']);
  });

  it('offers no search of fewer', async () => {
    await open({}, many(11));
    await click('Main');
    expect(screen.queryByRole('searchbox', { name: 'Search connections' })).toBeNull();
  });
});

describe('a change that is made', () => {
  it('leaves a deleted source at once, and does not move the person when the catalogues answer', async () => {
    const slow = held();
    await open({
      catalogue: slow.catalogue,
      saved: [source('ds-1', 'Main'), source('ds-2', 'Second')],
    });
    slow.hold();
    await click('Main');
    await click('Delete');
    expect(screen.queryByRole('button', { name: 'Main' })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Second' }));
    await click('Add source');
    await slow.answer();
    expect(screen.getByRole('heading', { name: 'What do you want to connect?' })).toBeTruthy();
  });

  const toSave = async (over: World) => {
    const made = await open(over);
    await click('Add source');
    await click('Metrics server');
    await click('Next');
    fireEvent.change(screen.getByRole('textbox', { name: /^Address/ }), {
      target: { value: 'https://metrics.example' },
    });
    await click('Test');
    await click('Next');
    return made;
  };

  it('is done with a save before the catalogues answer: the source can be worked with', async () => {
    const slow = held();
    await toSave({ catalogue: slow.catalogue });
    slow.hold();
    await click('Save source');
    await click('Metrics server', within(screen.getByRole('list', { name: 'Sources' })));
    expect(screen.getByRole('button', { name: 'Test' }).getAttribute('aria-disabled')).not.toBe(
      'true',
    );
  });

  it('leaves the person where they went while the save ran', async () => {
    let saved = () => undefined as void;
    await toSave({
      setUp: async () =>
        new Promise<void>((answer) => {
          saved = answer;
        }),
    });
    fireEvent.click(screen.getByRole('radio', { name: 'Workbench' }));
    await flush();
    await click('Save source');
    await click(/^Main/, within(screen.getByRole('toolbar', { name: 'Sources' })));
    await act(async () => {
      saved();
    });
    await flush();
    expect(screen.getByRole('region', { name: 'Main' })).toBeTruthy();
  });
});

describe('a canceled source', () => {
  it.each(['Cards', 'Workbench'])('leaves the focus on the first source in %s', async (layout) => {
    await open();
    fireEvent.click(screen.getByRole('radio', { name: layout }));
    await flush();
    await click('Add source');
    await click('Cancel');
    expect(document.activeElement?.tagName).toBe('BUTTON');
    expect(document.activeElement?.textContent).toContain('Main');
  });
});

describe('a plain address with plain HTTP off', () => {
  it('is refused at its field as it is typed, with no test', async () => {
    const asked: string[] = [];
    const { client } = await open({
      saved: [],
      refusal: (datasource) => {
        asked.push(datasource.settings.map(({ name, value }) => `${name}=${value}`).join(' '));
        return datasource.settings.some(
          ({ name, value }) => name === 'allow_insecure_http' && value === 'true',
        )
          ? null
          : {
              ok: false,
              issues: [
                { field: 'url', code: 'invalid' },
                { field: 'allow_insecure_http', code: 'invalid' },
              ],
            };
      },
    });
    await click('Metrics server');
    const address = () => screen.getByRole('textbox', { name: /^Address/ });
    fireEvent.change(address(), { target: { value: 'https://metrics.example' } });
    await flush();
    expect(asked).toEqual([]);
    fireEvent.change(address(), { target: { value: 'http://metrics.example' } });
    await flush();
    // At the switch, and as why Test is off; nothing is said at the address.
    expect(
      screen.getAllByText('Turn this on for this address, or change the address.').length,
    ).toBeGreaterThan(0);
    expect(address().getAttribute('aria-invalid')).not.toBe('true');
    expect(screen.getByRole('button', { name: 'Test' }).getAttribute('aria-disabled')).toBe('true');
    fireEvent.click(
      within(screen.getByRole('radiogroup', { name: 'Allow plain HTTP' })).getByRole('radio', {
        name: 'On',
      }),
    );
    await flush();
    expect(screen.queryByText('Turn this on for this address, or change the address.')).toBeNull();
    expect(screen.getByRole('button', { name: 'Test' }).getAttribute('aria-disabled')).not.toBe(
      'true',
    );
    expect(client.trySource).not.toHaveBeenCalled();
  });
});
