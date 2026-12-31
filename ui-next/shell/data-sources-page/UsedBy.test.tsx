// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Activity } from 'react';
import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import { connection, createTwin, fakeConnections, filled } from '../credentials-page/testing';
import { heldDrafts } from '../core/drafts';
import { createDataSourcesPage } from './DataSourcesPage';
import { source, tabStrip, world, type World } from './testing';
import type { Binding, CatalogSignal } from './types';

// Who reads a source, and where each connection reads a signal from.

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

const flush = async () => {
  await act(async () => {
    for (let turn = 0; turn < 40; turn += 1) {
      await Promise.resolve();
    }
  });
};

const BOUND: Binding = {
  provider: { pluginId: 'alpha', connection: 'default' },
  datasource: 'ds-1',
  values: [],
};
const CLAIM = {
  provider: { pluginId: 'alpha', connectionId: 'default' },
  source: { datasourceUid: 'ds-1' },
  kind: 'series',
  inputs: ['cluster'],
};
const OWN = {
  provider: { pluginId: 'beta', connectionId: 'b-1' },
  source: { datasourceUid: '' },
  kind: 'series',
};
const SIGNAL: CatalogSignal = { id: 'cpu', display: 'CPU', ...CLAIM, alternatives: [OWN] };

async function openSource(over: World) {
  const made = world({ saved: [source('ds-1', 'Main'), source('ds-2', 'Spare')], ...over });
  // What the host has, also while the page cannot read it. The page takes its client as it is when it is opened.
  const host = { saved: made.client.saved, readable: true };
  made.client.saved = async () => {
    if (!host.readable) {
      throw new Error('no answer');
    }

    return host.saved();
  };
  const page = createDataSourcesPage({
    client: made.client,
    credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
  });
  const connections = fakeConnections([
    connection('beta', 'b-1', 'East'),
    connection('alpha', 'a-1', 'Own'),
    connection('gamma', 'g-1', 'Deaf'),
  ]);
  const drawn = (mode: 'visible' | 'hidden') => (
    <Activity mode={mode}>
      <page.Page
        {...({
          connections: { store: connections.source },
          tabs: tabStrip().tabs,
        } as unknown as Parameters<typeof page.Page>[0])}
      />
    </Activity>
  );
  const show = () => render(drawn('visible'));
  const view = show();
  await flush();
  fireEvent.click(screen.getByRole('button', { name: 'Main' }));
  await flush();
  const east = () => within(screen.getByRole('group', { name: 'East' }));
  const hide = () => {
    view.rerender(drawn('hidden'));
  };

  return { ...made, world: host, connections, east, view, show, hide };
}

const providers = [
  { pluginId: 'alpha', name: 'Alpha', connections: [{ connection: 'default', name: 'Built in' }] },
  { pluginId: 'beta', name: 'Beta', connections: [] },
];

describe('who reads a source', () => {
  it('names what the source is where it says what a ticked connection tells it, and not the built-in that serves it', async () => {
    await openSource({ providers });
    expect(
      screen.getByText(
        'Metrics server is told the names, kinds and scopes of what is in a ticked connection, and runs the queries of its charts.',
      ),
    ).toBeTruthy();
  });

  it("offers the connections of plugins that serve signals, and not the source's own plugin or one that serves none", async () => {
    await openSource({ providers });
    expect(screen.getByRole('group', { name: 'East' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Own' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Deaf' })).toBeNull();
  });

  it('binds at a press and shows it once the list says so, and asks before it removes a binding', async () => {
    const { client, east } = await openSource({ providers });
    expect(client.addBinding).not.toHaveBeenCalled();
    fireEvent.click(east().getByRole('checkbox', { name: 'East' }));
    await flush();
    expect(client.addBinding).toHaveBeenCalledWith(
      { plugin: 'beta', connection: 'b-1' },
      { plugin: 'alpha', connection: 'default' },
      'ds-1',
      undefined,
      true,
    );
    expect(east().getByRole<HTMLInputElement>('checkbox', { name: 'East' }).checked).toBe(true);
    fireEvent.click(east().getByRole('checkbox', { name: 'East' }));
    expect(client.removeBinding).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog', { name: 'Remove this binding?' }).textContent).toContain(
      'cannot be entered again',
    );
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Remove' }));
    await flush();
    expect(client.removeBinding).toHaveBeenCalledWith(
      { plugin: 'beta', connection: 'b-1' },
      { plugin: 'alpha', connection: 'default' },
      'ds-1',
    );
  });

  it("asks the values that a bound connection's recipes read the source with", async () => {
    const { client, east } = await openSource({
      providers,
      bindings: { 'beta/b-1': [BOUND] },
      signals: [SIGNAL],
    });
    fireEvent.change(
      east().getByRole('textbox', { name: 'Name of this cluster in the source, for East' }),
      { target: { value: 'east-1' } },
    );
    fireEvent.click(east().getByRole('button', { name: 'Save values' }));
    await flush();
    expect(client.addBinding).toHaveBeenCalledWith(
      { plugin: 'beta', connection: 'b-1' },
      { plugin: 'alpha', connection: 'default' },
      'ds-1',
      [{ name: 'cluster', value: 'east-1' }],
      true,
    );
  });

  describe('the name of a connection in the source, typed and not saved', () => {
    const NAME = 'Name of this cluster in the source, for East';
    /** What the window calls it when it asks: whose name it is, for one whose field is not on screen. */
    const HELD = 'Name of this cluster in Main, for East';
    const shared = { ...CLAIM, source: { datasourceUid: 'ds-2' } };
    const EAST = { plugin: 'beta', connection: 'b-1' };
    const ALPHA = { plugin: 'alpha', connection: 'default' };
    const opened = async (
      bindings: readonly Binding[] = [BOUND, { ...BOUND, datasource: 'ds-2' }],
    ) => {
      const page = await openSource({
        providers,
        bindings: { 'beta/b-1': [...bindings] },
        signals: [{ ...SIGNAL, inputs: ['cluster', 'space'], alternatives: [shared] }],
      });
      const before = new Set(heldDrafts().map(({ id }) => id));
      return {
        ...page,
        field: () => page.east().getByRole<HTMLInputElement>('textbox', { name: NAME }),
        held: () =>
          heldDrafts()
            .filter(({ id }) => !before.has(id))
            .map(({ title }) => title),
      };
    };
    const type = (field: HTMLInputElement, value: string) => {
      fireEvent.change(field, { target: { value } });
    };

    it('is there when the page is left and shown again, and the window asks before it goes', async () => {
      const { field, held, view, show } = await opened();
      type(field(), 'east-1');
      expect(held()).toEqual([HELD]);
      view.unmount();
      expect(held()).toEqual([HELD]);
      show();
      await flush();

      expect(field().value).toBe('east-1');
      type(field(), '');
      expect(held()).toEqual([]);
    });

    it('is of one source: another has its own', async () => {
      const { field } = await opened();
      type(field(), 'east-1');
      fireEvent.click(screen.getByRole('button', { name: 'Sources' }));
      await flush();
      fireEvent.click(screen.getByRole('button', { name: 'Spare' }));
      await flush();

      expect(field().value).toBe('');
    });

    // Every state of one typed name. "old" is saved, and the person types "new". `field`: what the field holds then, and `null` where there is none. `asks`: whether the window asks about the name before it goes. `saved`: what the host has.
    describe('in each of its states', () => {
      type Opened = Awaited<ReturnType<typeof opened>>;
      type Then = {
        readonly field: string | null;
        readonly asks: boolean;
        readonly saved: string | undefined;
        /** What the page says that another window changed. */
        readonly said?: string;
        /** The name that the field says is saved now; empty for none. */
        readonly note?: string;
      };
      const OLD: Binding = { ...BOUND, values: [{ name: 'cluster', value: 'old' }] };
      const press = (page: Opened) => {
        fireEvent.click(page.east().getByRole('button', { name: 'Save values' }));
      };
      const look = async () => {
        fireEvent.focus(window);
        await flush();
      };
      const elsewhere = async (page: Opened, value: string) => {
        await page.client.addBinding(EAST, ALPHA, 'ds-1', [{ name: 'cluster', value }]);
      };
      /** The save of this page waits, and answers as it is told. */
      const slowly = (page: Opened) => {
        const save = page.client.addBinding.getMockImplementation()!;
        const { promise, resolve, reject } = Promise.withResolvers<void>();
        page.client.addBinding.mockImplementationOnce(async (...args) => {
          await promise;
          await save(...args);
        });
        return {
          saves: async () => {
            resolve();
            await flush();
          },
          refuses: async () => {
            reject(new Error('no'));
            await flush();
          },
        };
      };
      const unreadable = (page: Opened) => {
        page.world.readable = false;
        return () => {
          page.world.readable = true;
        };
      };
      const pressed = async (page: Opened) => {
        const save = slowly(page);
        press(page);
        await flush();
        return save;
      };

      const STATES: ReadonlyArray<
        readonly [string, (page: Opened) => Promise<void>, Then, Binding?]
      > = [
        ['typed', async () => Promise.resolve(), { field: 'new', asks: true, saved: 'old' }],
        [
          'typed back',
          async (page) => {
            type(page.field(), 'old');
          },
          { field: 'old', asks: false, saved: 'old' },
        ],
        [
          'being saved',
          async (page) => {
            await pressed(page);
          },
          { field: 'new', asks: true, saved: 'old' },
        ],
        [
          'saved',
          async (page) => {
            press(page);
            await flush();
          },
          { field: 'new', asks: false, saved: 'new' },
        ],
        [
          'typed on while it is saved',
          async (page) => {
            const save = await pressed(page);
            type(page.field(), 'newer');
            await save.saves();
          },
          { field: 'newer', asks: true, saved: 'new', note: 'new' },
        ],
        [
          'typed back to the old one while it is saved',
          async (page) => {
            const save = await pressed(page);
            type(page.field(), 'old');
            await look();
            await save.saves();
          },
          { field: 'old', asks: true, saved: 'new', note: 'new' },
        ],
        [
          'typed on and back while it is saved',
          async (page) => {
            const save = await pressed(page);
            type(page.field(), 'newer');
            type(page.field(), 'new');
            await save.saves();
          },
          { field: 'new', asks: false, saved: 'new' },
        ],
        [
          'refused',
          async (page) => {
            const save = await pressed(page);
            await save.refuses();
          },
          { field: 'new', asks: true, saved: 'old' },
        ],
        [
          'typed back to the old one while it is saved, and refused',
          async (page) => {
            const save = await pressed(page);
            type(page.field(), 'old');
            await save.refuses();
          },
          { field: 'old', asks: false, saved: 'old' },
        ],
        [
          'saved, and the answer lost',
          async (page) => {
            const save = page.client.addBinding.getMockImplementation()!;
            page.client.addBinding.mockImplementationOnce(async (...args) => {
              await save(...args);
              throw new Error('no answer');
            });
            press(page);
            await flush();
          },
          { field: 'new', asks: false, saved: 'new' },
        ],
        [
          'saved, and the list not read after it',
          async (page) => {
            const save = await pressed(page);
            unreadable(page);
            await save.saves();
          },
          { field: 'new', asks: true, saved: 'new' },
        ],
        [
          'saved, and the list read later',
          async (page) => {
            const save = await pressed(page);
            const readable = unreadable(page);
            await save.saves();
            readable();
            await look();
          },
          { field: 'new', asks: false, saved: 'new' },
        ],
        [
          'typed back to the old one while it is saved, and the list not read after it',
          async (page) => {
            const save = await pressed(page);
            type(page.field(), 'old');
            unreadable(page);
            await save.saves();
            await look();
          },
          { field: 'old', asks: true, saved: 'new' },
        ],
        [
          'saved by another window too',
          async (page) => {
            await elsewhere(page, 'new');
            await look();
          },
          { field: 'new', asks: false, saved: 'new' },
        ],
        [
          'another one saved by another window',
          async (page) => {
            await elsewhere(page, 'theirs');
            await look();
          },
          { field: 'new', asks: true, saved: 'theirs', note: 'theirs' },
        ],
        [
          'another one saved by another window, not seen before the press: it is said first',
          async (page) => {
            await elsewhere(page, 'theirs');
            press(page);
            await flush();
          },
          { field: 'new', asks: true, saved: 'theirs', note: 'theirs' },
        ],
        [
          'emptied by another window, not seen before the press: it is said first',
          async (page) => {
            await page.client.addBinding(EAST, ALPHA, 'ds-1', []);
            press(page);
            await flush();
          },
          { field: 'new', asks: true, saved: undefined, note: '' },
        ],
        [
          'another field changed by another window, not seen before the press: it is said first',
          async (page) => {
            await page.client.addBinding(EAST, ALPHA, 'ds-1', [
              { name: 'cluster', value: 'old' },
              { name: 'space', value: 'theirs' },
            ]);
            press(page);
            await flush();
          },
          {
            field: 'new',
            asks: true,
            saved: 'old',
            said: 'Another window changed the name of this space to \u201ctheirs\u201d. Press Save values again to save yours.',
          },
        ],
        [
          'typed with a second one, and saved by another window too, not seen before the press: the second is saved',
          async (page) => {
            type(
              page
                .east()
                .getByRole<HTMLInputElement>('textbox', {
                  name: 'Name of this space in the source, for East',
                }),
              'mine',
            );
            await elsewhere(page, 'new');
            press(page);
            await flush();
          },
          { field: 'new', asks: false, saved: 'new' },
        ],
        [
          'its binding removed by another window, not seen before the press: it is said',
          async (page) => {
            await page.client.removeBinding(EAST, ALPHA, 'ds-1');
            press(page);
            await flush();
          },
          {
            field: null,
            asks: false,
            saved: undefined,
            said: 'East does not read this source any more: another window changed that.',
          },
        ],
        [
          'pressed again once that was said',
          async (page) => {
            await elsewhere(page, 'theirs');
            press(page);
            await flush();
            press(page);
            await flush();
          },
          { field: 'new', asks: false, saved: 'new' },
        ],
        [
          'saved while the page is hidden',
          async (page) => {
            const save = await pressed(page);
            page.hide();
            await save.saves();
          },
          { field: null, asks: false, saved: 'new' },
        ],
        [
          'typed back to the old one, and saved while the page is hidden',
          async (page) => {
            const save = await pressed(page);
            type(page.field(), 'old');
            page.hide();
            await save.saves();
          },
          // The page is still in the document, with its note.
          { field: null, asks: true, saved: 'new', note: 'new' },
        ],
        [
          'saved while the page is closed',
          async (page) => {
            const save = await pressed(page);
            page.view.unmount();
            await save.saves();
          },
          { field: null, asks: false, saved: 'new' },
        ],
        [
          'refused while the page is closed',
          async (page) => {
            const save = await pressed(page);
            page.view.unmount();
            await save.refuses();
          },
          { field: null, asks: true, saved: 'old' },
        ],
        [
          'saved while the page was closed and opened again',
          async (page) => {
            const save = await pressed(page);
            page.view.unmount();
            page.show();
            await flush();
            await save.saves();
          },
          { field: 'new', asks: false, saved: 'new' },
        ],
        [
          'its binding removed here',
          async (page) => {
            fireEvent.click(page.east().getByRole('checkbox', { name: 'East' }));
            fireEvent.click(
              within(screen.getByRole('dialog')).getByRole('button', { name: 'Remove' }),
            );
            await flush();
          },
          { field: null, asks: false, saved: undefined },
        ],
        [
          'its binding removed by another window',
          async (page) => {
            await page.client.removeBinding(EAST, ALPHA, 'ds-1');
            await look();
          },
          { field: null, asks: false, saved: undefined },
        ],
        [
          'its binding removed while the page is closed, which is opened again',
          async (page) => {
            page.view.unmount();
            await page.client.removeBinding(EAST, ALPHA, 'ds-1');
            page.show();
            await flush();
          },
          { field: null, asks: false, saved: undefined },
        ],
        [
          'its source deleted, whose binding was of every source',
          async (page) => {
            await page.client.remove(ALPHA, 'ds-1');
            await look();
          },
          { field: null, asks: false, saved: 'old' },
          { ...OLD, datasource: '' },
        ],
        [
          'its connection removed, with its binding',
          async (page) => {
            await page.client.removeBinding(EAST, ALPHA, 'ds-1');
            act(() => {
              page.connections.set([connection('alpha', 'a-1', 'Own')]);
            });
            await flush();
          },
          { field: null, asks: false, saved: undefined },
        ],
        [
          'its connection not listed for now, and its binding still saved',
          async (page) => {
            act(() => {
              page.connections.set([connection('alpha', 'a-1', 'Own')]);
            });
            await flush();
          },
          { field: null, asks: true, saved: 'old' },
        ],
      ];

      for (const [state, happens, then, binding = OLD] of STATES) {
        it(state, async () => {
          const page = await opened([binding]);
          expect(page.field().value).toBe('old');
          type(page.field(), 'new');
          await happens(page);

          const field = screen
            .queryAllByRole<HTMLInputElement>('textbox', { name: NAME })
            .find((one) => one.closest('[style*="none"]') === null);
          expect(field?.value ?? null).toBe(then.field);
          expect(page.held()).toEqual(then.asks ? [HELD] : []);
          const { bindings } = await page.world.saved();
          expect(bindings[0]?.values[0]?.value).toBe(then.saved);
          const { note } = then;
          expect(
            screen.queryByText(/is saved now\. Save values \w+ (it|this one)\.$/)?.textContent,
          ).toBe(
            note === undefined
              ? undefined
              : note === ''
                ? 'No name is saved now. Save values saves this one.'
                : `\u201c${note}\u201d is saved now. Save values replaces it.`,
          );
          expect(screen.queryByText(/another window/i)?.textContent).toBe(then.said);
        });
      }
    });

    it('is asked about by the name that its source has then', async () => {
      const page = await opened();
      type(page.field(), 'east-1');
      await page.client.save(ALPHA, { ...source('ds-1', 'Main'), name: 'Central' });
      fireEvent.focus(window);
      await flush();

      expect(page.held()).toEqual(['Name of this cluster in Central, for East']);
    });

    it('stays with a binding of its own source, whatever its plugin lists: the host takes that binding away with the source', async () => {
      const page = await opened();
      type(page.field(), 'east-1');
      page.client.list = async () => ({ datasources: [], droppedValues: 0 });
      fireEvent.focus(window);
      await flush();

      expect(page.held()).toEqual([HELD]);
    });

    describe('where the binding is of every source of the plugin', () => {
      const every = async () => opened([{ ...BOUND, datasource: '' }]);

      it('stays while its source is there', async () => {
        const page = await every();
        type(page.field(), 'east-1');
        fireEvent.focus(window);
        await flush();

        expect(page.field().value).toBe('east-1');
        expect(page.held()).toEqual([HELD]);
      });

      it('goes with its source, and that of another source stays', async () => {
        const page = await every();
        type(page.field(), 'east-1');
        fireEvent.click(screen.getByRole('button', { name: 'Sources' }));
        await flush();
        fireEvent.click(screen.getByRole('button', { name: 'Spare' }));
        await flush();
        type(page.field(), 'east-2');
        expect(page.held()).toEqual([HELD, 'Name of this cluster in Spare, for East']);
        await page.client.remove(ALPHA, 'ds-1');
        fireEvent.focus(window);
        await flush();

        expect(page.held()).toEqual(['Name of this cluster in Spare, for East']);
        expect(page.field().value).toBe('east-2');
      });

      it('goes when the page is shown again after its source went, and not while the sources cannot be read', async () => {
        const page = await every();
        type(page.field(), 'east-1');
        page.view.unmount();
        await page.client.remove(ALPHA, 'ds-1');
        const { list } = page.client;
        page.client.list = async () => {
          throw new Error('no answer');
        };
        page.show();
        await flush();
        expect(page.held()).toEqual([HELD]);

        page.client.list = list;
        fireEvent.focus(window);
        await flush();
        expect(page.held()).toEqual([]);
      });
    });
  });

  it('chooses one source that a connection reads from, for every signal it can, with single signals behind More', async () => {
    const memory: CatalogSignal = { ...SIGNAL, id: 'memory', display: 'Memory' };
    const { client, east } = await openSource({
      providers,
      bindings: { 'beta/b-1': [BOUND] },
      signals: [SIGNAL, memory],
    });
    expect(east().queryByRole('combobox', { name: 'CPU of East from' })).toBeNull();
    expect(east().getAllByRole('combobox')).toHaveLength(1);
    fireEvent.change(east().getByRole('combobox', { name: 'East reads from' }), {
      target: { value: JSON.stringify(['alpha', 'default', 'ds-1']) },
    });
    await flush();
    expect(client.setPreference.mock.calls).toEqual(
      ['cpu', 'memory'].map((signal) => [
        { plugin: 'beta', connection: 'b-1' },
        signal,
        { plugin: 'alpha', connection: 'default' },
        'ds-1',
      ]),
    );
    fireEvent.click(east().getByRole('button', { name: 'More' }));
    expect(east().getByRole('combobox', { name: 'CPU of East from' }).textContent).toContain(
      'Automatic',
    );
  });

  it('says whose definition a signal of another plugin is', async () => {
    const lent: CatalogSignal = { ...SIGNAL, id: 'gamma.cpu', by: 'gamma' };
    const { east } = await openSource({
      providers,
      bindings: { 'beta/b-1': [BOUND] },
      signals: [SIGNAL, lent],
    });
    fireEvent.click(east().getByRole('button', { name: 'More' }));
    expect(east().getByRole('combobox', { name: 'CPU from gamma of East from' })).toBeTruthy();
    expect(east().getByRole('combobox', { name: 'CPU of East from' })).toBeTruthy();
  });

  it('keeps a saved choice with its way back, though the catalogue answers nothing', async () => {
    const { client, east } = await openSource({
      providers,
      preferences: {
        'beta/b-1': [
          {
            signal: 'cpu',
            source: { pluginId: 'alpha', connection: 'default' },
            datasource: 'ds-1',
          },
        ],
      },
      signals: [{ ...SIGNAL, alternatives: [] }],
    });
    const from = east().getByRole('combobox', { name: 'East reads from' });
    expect(from.textContent).toContain('Main');
    fireEvent.change(from, { target: { value: 'automatic' } });
    await flush();
    expect(client.setPreference).toHaveBeenCalledWith(
      { plugin: 'beta', connection: 'b-1' },
      'cpu',
      null,
      '',
    );
  });
});
