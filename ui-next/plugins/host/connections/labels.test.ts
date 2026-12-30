import { describe, expect, it } from 'vitest';
import { createPanelStore } from '../../../shell/core/panel';
import type { TabContext } from '../../../shell/core/tabs';
import { acme } from '../../testing';
import { ConnectionNames } from '../../../shell/connections/connectionName';
import { connection, connectionStore } from '../home/homeTesting';
import type { PluginEntry } from '../../loader/pluginStore';
import { contextResolver } from '../pages/tabContext';
import { labelled, labelOf } from '../../../shell/connections/labels';
import { pickerOf } from './picker';
import type { HostConnection } from '../../../shell/connections/types';

const row = (key: string, name: string, detail?: string): HostConnection =>
  connection('acme', key, name, 'connected', detail === undefined ? {} : { detail });
const labels = (rows: readonly HostConnection[]) => labelled(rows).map(labelOf);

/** The same numbers on every run. */
function random(seed: number) {
  let state = seed;
  return (n: number): number => {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    return (state >>> 16) % n;
  };
}

describe('what a connection is called', () => {
  it('is its name, also where a connection of another plugin has it', () => {
    expect(
      labels([row('k-1', 'north'), row('k-2', 'south'), connection('beta', 'k-1', 'north')]),
    ).toEqual(['north', 'south', 'north']);
  });

  it('says what the host says beside the name where two have it, and a short code of the key where that says nothing', () => {
    expect(labels([row('k-1', 'prod', 'eu'), row('k-2', 'prod', 'us')])).toEqual([
      'prod (eu)',
      'prod (us)',
    ]);
    const [bare, eu] = labels([row('kind-prod-57a082bd74', 'prod'), row('k-2', 'prod', 'eu')]);
    expect(bare).toMatch(/^prod \([0-9a-f]{4}\)$/);
    expect(eu).toBe('prod (eu)');
    expect(labels([row('k-1', 'prod', 'eu'), row('k-2', 'prod', 'eu')])).toEqual([
      expect.stringMatching(/^prod \(eu, [0-9a-f]{4}\)$/),
      expect.stringMatching(/^prod \(eu, [0-9a-f]{4}\)$/),
    ]);
    // A text of a line's length is no name.
    expect(labels([row('k-1', 'prod', 'x'.repeat(60)), row('k-2', 'prod')])[0]).toMatch(
      /^prod \([0-9a-f]{4}\)$/,
    );
  });

  it('keeps the code while others of the name come and go', () => {
    const [first] = labels([row('k-1', 'prod'), row('k-2', 'prod')]);
    expect(labels([row('k-0', 'prod'), row('k-3', 'prod'), row('k-1', 'prod')])[2]).toBe(first);
  });

  it('is never what another connection is really called', () => {
    const [code] = labels([row('k-1', 'prod'), row('k-2', 'prod')]);
    const rows = [
      row('k-1', 'prod'),
      row('k-2', 'prod'),
      row('k-3', code),
      row('k-4', 'stage', 'eu'),
      row('k-5', 'stage'),
      row('k-6', 'stage (eu)'),
    ];
    const said = labels(rows);
    expect(said[2]).toBe(code);
    expect(said[5]).toBe('stage (eu)');
    expect(new Set(said).size).toBe(rows.length);
  });

  it('tells near keys far apart, and two keys with one code by their order', () => {
    const near = labels(Array.from({ length: 40 }, (_, at) => row(`k-${String(at)}`, 'prod'))).map(
      (label) => /\((.*)\)/.exec(label)?.[1] ?? '',
    );
    // Of four characters at least three differ between two neighbours, nearly always.
    const same = near
      .slice(1)
      .map((code, at) => [...code].filter((one, i) => one === near[at][i]).length);
    expect(same.filter((count) => count > 1).length).toBeLessThan(4);

    const rows = [row('9ybh', 'prod'), row('4xka', 'prod')];
    const collide = labelled(rows, [], () => 'cfb57da1').map(labelOf);
    expect(collide).toEqual(['prod (cfb57da1, 2)', 'prod (cfb57da1)']);
    expect(labelled(rows.toReversed(), [], () => 'cfb57da1').map(labelOf)).toEqual(
      collide.toReversed(),
    );
  });

  it('counts one that is gone and still named: neither says the name alone', () => {
    const rows = [row('k-new', 'prod')];
    const both = [
      ...labelled(rows, [{ plugin: 'acme', key: 'k-old', name: 'prod' }]),
      ...labelled([{ plugin: 'acme', key: 'k-old', name: 'prod' }], rows),
    ].map(labelOf);
    expect(both).toEqual(labels([row('k-new', 'prod'), row('k-old', 'prod')]));
    expect(new Set(both).size).toBe(2);
  });

  it('tells every connection of a plugin apart, whatever the names and in whatever order, and holds no key', () => {
    const next = random(31);
    const names = ['prod', 'prod (eu)', 'stage', 'Unnamed connection'];
    for (let round = 0; round < 300; round += 1) {
      const rows = Array.from({ length: 1 + next(12) }, (_, at) =>
        row(
          `secret-${String(round)}-${String(at)}`,
          names[next(names.length)],
          [undefined, 'eu', 'us'][next(3)],
        ),
      );
      const said = labels(rows);
      expect(new Set(said).size).toBe(rows.length);
      expect(said.some((label) => label?.includes('secret'))).toBe(false);
      expect(labels(rows.toReversed()).reverse()).toEqual(said);
    }
  });
});

describe('the label of a connection', () => {
  it('is one in the picker, the tabs and the bottom panel, and stays while the list is the same, over random pages, orders and closes', () => {
    const next = random(7);
    const rows = labelled([
      row('p-1', 'prod'),
      row('p-2', 'prod'),
      row('p-3', 'prod', 'eu'),
      row('p-4', 'stage'),
    ]);
    const entry: PluginEntry = { id: 'acme', name: 'Acme', phase: 'ready', contribution: acme() };
    const names = new ConnectionNames();
    names.follow(connectionStore(rows));
    const contextOf = contextResolver(
      { getSnapshot: () => [entry], subscribe: () => () => undefined },
      names,
    );
    const said = new Map(rows.map((one) => [one.key, labelOf(one)]));
    const picker = pickerOf({
      plugin: 'acme',
      connections: rows,
      named: 'p-1',
      text: undefined,
      icon: 'server',
      onOpen: () => undefined,
      onChoose: () => undefined,
    });
    expect(picker?.options.map(({ id, label }) => [id, label])).toEqual([...said]);

    const panel = createPanelStore();
    panel.registerTool({ id: 'terminal', label: 'Terminal', icon: 'box' });
    const open = new Map<string, string>();
    for (let step = 0; step < 600; step += 1) {
      const key = rows[next(rows.length)].key;
      const act = next(4);
      if (act < 2) {
        const opened = panel.openSession({
          tool: 'terminal',
          plugin: 'host',
          title: `s${String(step)}`,
          context: contextOf('acme', key),
        });
        if (opened.status === 'done') {
          open.set(opened.id, key);
        }
      } else if (open.size > 0) {
        const id = [...open.keys()][next(open.size)];
        panel.closeSession(id);
        open.delete(id);
      }

      const page: TabContext | undefined =
        next(3) === 0 ? undefined : contextOf('acme', rows[next(rows.length)].key);
      for (const [id, of] of open) {
        const scope = panel.selectors.sessionItem(panel.getSnapshot(), id, page)?.scope;
        expect(['', said.get(of)]).toContain(scope);
      }
    }
  });

  it('follows the list: a session that is open says what its connection is called now', () => {
    const panel = createPanelStore();
    panel.registerTool({ id: 'terminal', label: 'Terminal', icon: 'box' });
    const opened = panel.openSession({
      tool: 'terminal',
      plugin: 'host',
      title: 'orders',
      context: { plugin: { id: 'acme', name: 'Acme' }, connection: { id: 'p-1', name: 'prod' } },
    });
    const before = panel.getSnapshot();
    panel.nameConnections(() => undefined);
    expect(panel.getSnapshot()).toBe(before);
    panel.nameConnections((plugin, key) =>
      plugin === 'acme' && key === 'p-1' ? 'prod (eu)' : undefined,
    );
    expect(
      opened.status === 'done' && panel.selectors.sessionItem(panel.getSnapshot(), opened.id)?.name,
    ).toBe('orders · prod (eu)');
  });

  it('has the app beside it in the panel where another app has a connection of that label, whatever is open', () => {
    const entries: readonly PluginEntry[] = ['acme', 'beta'].map((id) => ({
      id,
      name: id,
      phase: 'ready',
      contribution: acme({ plugin: { name: id === 'acme' ? 'Acme' : 'Beta' } }),
    }));
    const names = new ConnectionNames();
    names.follow(
      connectionStore([
        row('p-1', 'prod'),
        connection('beta', 'p-1', 'prod'),
        connection('beta', 'p-2', 'stage'),
      ]),
    );
    const contextOf = contextResolver(
      { getSnapshot: () => entries, subscribe: () => () => undefined },
      names,
    );
    expect(['acme', 'beta'].map((plugin) => contextOf(plugin, 'p-1')?.connection?.name)).toEqual([
      'prod · Acme',
      'prod · Beta',
    ]);
    expect(contextOf('beta', 'p-2')?.connection?.name).toBe('stage');
    // The tabs say the app in their own way.
    expect(names.named('acme', 'p-1')).toBe('prod');
  });
});
