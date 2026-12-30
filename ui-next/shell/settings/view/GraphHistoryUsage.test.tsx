import type { GraphCatalogResult, GraphHistoryInfo } from '@omniviewdev/runtime/models';
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
  type RenderResult,
} from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { expectNoProse, tipProse } from '@omniviewdev/runtime/ui/testing';
import type { ConnectionsClient, ListedPlugin } from '../connectionsService';
import {
  EXCLUDED_SETTING,
  NOTICED_SETTING,
  RECORDED_SETTING,
  RECORD_SETTING,
  type RecordedClient,
} from '../model/recordedConnections';
import { category, setting } from '../model/testing';
import type { HostCommit, HostSnapshot } from '../model/types';
import type { ResourcesSource } from './connectionReadings';
import { GraphHistoryConnections } from './GraphHistoryConnections';
import { FILLS_WITHIN_DAYS, NEAR_LIMIT } from './historyUsage';
import type { AccessSource } from './recordedAccess';

// What the Resource history page says of how it records and of how much each connection's history holds: the mode, the switch of each connection in both modes, the size of each connection's history against its limit with its marks, and the figures of each connection. The page carries
// numbers and marks and no sentence, in every state; each name a mark or a figure puts in a tip is at most three words. The size and the days come from a fake usage and a fake clock. Invented names (Acme, East, West, North, Sprocket).

const MIB = 1_048_576;
const DAY = 86_400_000;
const NOW = Date.UTC(2026, 11, 20, 12);
const instant = (ms: number): string => String(ms * 1000);
const NOON = Date.UTC(2026, 11, 4, 12);

const PLUGINS: readonly ListedPlugin[] = [
  {
    plugin: 'acme',
    connections: [
      { id: 'east', name: 'East' },
      { id: 'west', name: 'West' },
      { id: 'north', name: 'North' },
    ],
  },
];

/** What the host holds: a setting left out is one it does not declare. */
type Held = {
  connections?: string;
  excluded?: string;
  record?: string;
  enabled?: boolean;
  noticed?: boolean;
};

/** A host that answers from memory, and the commits it was asked to make. */
type FakeHost = {
  readonly client: RecordedClient;
  readonly commits: Array<Readonly<Record<string, unknown>>>;
};

function hostWith(initial: Held): FakeHost {
  const held: Held = { connections: '[]', ...initial };
  const commits: Array<Readonly<Record<string, unknown>>> = [];
  const snapshot = (): HostSnapshot => ({
    categories: {
      graphHistory: category('graphHistory', 'Resource history', '', 'LuHistory', [
        ...(held.enabled === undefined
          ? []
          : [setting('enabled', 'toggle', 'Enabled', '', held.enabled)]),
        ...(held.record === undefined
          ? []
          : [setting('record', 'text', 'Record', '', held.record)]),
        setting('connections', 'text', 'Recorded connections', '', held.connections ?? '[]'),
        ...(held.excluded === undefined
          ? []
          : [setting('excluded', 'text', 'Left-out connections', '', held.excluded)]),
        ...(held.noticed === undefined
          ? []
          : [setting('noticed', 'toggle', 'Recording notice', '', held.noticed)]),
      ]),
    },
  });
  const client: RecordedClient = {
    snapshot: async () => snapshot(),
    commit: async (_scope, values): Promise<HostCommit> => {
      commits.push(values);
      for (const [id, value] of Object.entries(values)) {
        if (id === RECORDED_SETTING && typeof value === 'string') {
          held.connections = value;
        } else if (id === EXCLUDED_SETTING && typeof value === 'string') {
          held.excluded = value;
        } else if (id === RECORD_SETTING && typeof value === 'string') {
          held.record = value;
        } else if (id === NOTICED_SETTING && typeof value === 'boolean') {
          held.noticed = value;
        }
      }

      return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
    },
    onChanged: () => () => undefined,
  };
  return { client, commits };
}

const listing = (plugins: readonly ListedPlugin[]): ConnectionsClient => ({
  list: async () => plugins,
  onChanged: () => () => undefined,
});

/**
 * What the host says of each connection: whether it is connected and since when its own history begins, and, for a connected one, how much its history holds (`used`) of what it may hold (`cap`: two gibibytes unless the test says, and zero for the
 * host that sets no limit). A connection that is not connected is told no size, which the host says as zeros.
 */
function usage(options: {
  readonly used: number;
  readonly cap?: number;
  readonly over?: boolean;
  readonly connected?: Readonly<Record<string, number | undefined>>;
}): AccessSource {
  const whole = {
    fileBytes: 0,
    logBytes: 0,
    usedBytes: options.used,
    freeBytes: 0,
    historyStart: '',
  };
  const none = { usedBytes: 0, capBytes: 0, overCap: false };
  const size = {
    usedBytes: options.used,
    capBytes: options.cap ?? 2048 * MIB,
    overCap: options.over === true,
  };
  return async (_plugin, connection) => {
    const since = options.connected?.[connection];
    return {
      available: true,
      usage: whole,
      size: since === undefined ? none : size,
      historyStart: since === undefined ? '' : instant(since),
      settings: [],
      neighbourhoodDepth: 2,
      skipped: [],
      recording: {
        connected: since !== undefined,
        environment: since !== undefined,
        unrecordedRelationships: [],
        types: [{ type: 'acme::Sprocket', state: 'recording', partial: false }],
      },
    } satisfies GraphHistoryInfo;
  };
}

const catalogOf = (
  count: number,
  rest: { readonly truncated?: boolean; readonly partial?: boolean } = {},
): GraphCatalogResult => ({
  types: [
    { name: 'acme::Sprocket', count: Math.ceil(count / 2) },
    { name: 'acme::Widget', count: Math.floor(count / 2) },
  ],
  relationships: [],
  labelKeys: [],
  coverage: {
    partial: rest.partial === true,
    unobserved: [],
    unobservedTotal: 0,
    historyStart: '',
    beforeHistoryStart: false,
    skipped: [],
  },
  truncation: {
    truncated: rest.truncated === true,
    causes: rest.truncated === true ? ['rows'] : [],
  },
  settled: '',
});

const counts =
  (held: Readonly<Record<string, GraphCatalogResult | undefined>>): ResourcesSource =>
  async (_plugin, connection) => {
    const catalog = held[connection];
    if (catalog === undefined) {
      throw new Error('UNAVAILABLE');
    }

    return catalog;
  };

function draw(
  host: FakeHost,
  access: AccessSource,
  resources: ResourcesSource,
  plugins: readonly ListedPlugin[] = PLUGINS,
): RenderResult {
  return render(
    <GraphHistoryConnections
      level="h3"
      settings={host.client}
      connections={listing(plugins)}
      access={access}
      resources={resources}
      now={() => NOW}
    />,
  );
}

/**
 * Every tip that the parts this slice adds carry is a name, by the rule of the guard (`tipProse`): the first line has at most three words (values are no words), and a second line is only the shortcut a trigger names, which none of them has. It reads
 * the tips of the figures of the rows, of the mark of a connection near its limit and of the mode control, and fails when it finds none, so that a selector that drifts cannot make it pass for nothing.
 */
function expectTipsAreNames(container: HTMLElement): void {
  const added = container.querySelectorAll(
    '[data-ov-part="figures"], [data-ov-part="figures"] *, [data-settings-part="usage-mark"], [data-ov-part="record-mode"], [data-ov-part="record-mode"] *',
  );
  const tips = [...added].filter((element) => element.hasAttribute('data-ov-tip'));
  expect(tips.length, 'a tip of the parts this slice adds').toBeGreaterThan(0);
  for (const element of tips) {
    expect(
      tipProse(element).map((entry) => `${entry.kind}: ${entry.text}`),
      element.getAttribute('data-ov-tip') ?? '',
    ).toEqual([]);
  }
}

const switchOf = (name: string): HTMLElement =>
  screen.getByRole('switch', { name: `Record history of ${name}` });
const ready = async (name: string): Promise<HTMLElement> => {
  const found = await screen.findByRole('switch', { name: `Record history of ${name}` });
  await waitFor(() => {
    expect(found).not.toHaveAttribute('aria-disabled');
  });
  return found;
};

afterEach(cleanup);

describe('the mode', () => {
  it('is one control with two values, All and Chosen, with a glyph and a name for each, the chosen one set, and no sentence', async () => {
    for (const mode of ['all', 'chosen']) {
      const { container, unmount } = draw(
        hostWith({ record: mode }),
        usage({ used: 0 }),
        counts({}),
      );
      const group = await screen.findByRole('radiogroup', { name: 'Record' });
      const all = within(group).getByRole('radio', { name: 'All' });
      const chosen = within(group).getByRole('radio', { name: 'Chosen' });

      expect(all).toHaveAttribute('aria-checked', String(mode === 'all'));
      expect(chosen).toHaveAttribute('aria-checked', String(mode === 'chosen'));
      expect(all.getAttribute('data-ov-tip')).toBe('Every connection');
      expect(chosen.getAttribute('data-ov-tip')).toBe('Only chosen');
      expect(all.querySelector('svg')).not.toBeNull();
      expect(chosen.querySelector('svg')).not.toBeNull();
      expectNoProse(container);
      expectTipsAreNames(container);
      unmount();
    }
  });

  it('is saved with one write when another value is chosen, and the notice that recording began is then remembered as seen', async () => {
    const host = hostWith({ record: 'all', excluded: '[]', noticed: false });
    draw(host, usage({ used: 0 }), counts({}));

    fireEvent.click(await screen.findByRole('radio', { name: 'Chosen' }));

    await waitFor(() => {
      expect(host.commits).toEqual([{ [RECORD_SETTING]: 'chosen', [NOTICED_SETTING]: true }]);
    });
    await waitFor(() => {
      expect(screen.getByRole('radio', { name: 'Chosen' })).toHaveAttribute('aria-checked', 'true');
    });
    // In Chosen the switches say what was chosen: nothing.
    expect(switchOf('East')).toHaveAttribute('aria-checked', 'false');
  });

  it('marks the change the host did not save, in the words of the host, and leaves the control where it was', async () => {
    const refusing = hostWith({ record: 'all', excluded: '[]' });
    const client: RecordedClient = {
      ...refusing.client,
      commit: async () => Promise.reject(new Error('The host refused.')),
    };
    render(
      <GraphHistoryConnections
        level="h3"
        settings={client}
        connections={listing(PLUGINS)}
        access={usage({ used: 0 })}
        resources={counts({})}
        now={() => NOW}
      />,
    );

    fireEvent.click(await screen.findByRole('radio', { name: 'Chosen' }));

    const mark = await screen.findByRole('img', { name: 'Not saved' });
    expect(mark.getAttribute('data-ov-tip')).toContain('The host refused.');
    expect(screen.getByRole('radio', { name: 'All' })).toHaveAttribute('aria-checked', 'true');
  });
});

describe('the switch of a connection, which means "record this one" in both modes', () => {
  it('is on for every connection in All but the ones left out, and a connection is left out by turning it off', async () => {
    const host = hostWith({
      record: 'all',
      excluded: '[{"plugin":"acme","connection":"west"}]',
      connections: '[{"plugin":"acme","connection":"north"}]',
    });
    draw(host, usage({ used: 0 }), counts({}));

    const east = await ready('East');
    expect(east).toHaveAttribute('aria-checked', 'true');
    expect(switchOf('West'), 'left out').toHaveAttribute('aria-checked', 'false');
    expect(switchOf('North'), 'chosen in the other mode, which says nothing here').toHaveAttribute(
      'aria-checked',
      'true',
    );

    fireEvent.click(east);
    await waitFor(() => {
      expect(host.commits).toEqual([
        {
          [EXCLUDED_SETTING]:
            '[{"plugin":"acme","connection":"west"},{"plugin":"acme","connection":"east"}]',
        },
      ]);
    });
    await waitFor(() => {
      expect(switchOf('East')).toHaveAttribute('aria-checked', 'false');
    });

    fireEvent.click(await ready('West'));
    await waitFor(() => {
      expect(host.commits.at(-1)).toEqual({
        [EXCLUDED_SETTING]: '[{"plugin":"acme","connection":"east"}]',
      });
    });
    await waitFor(() => {
      expect(switchOf('West')).toHaveAttribute('aria-checked', 'true');
    });
  });

  it('is on in Chosen for the connections that were chosen, and turning one on chooses it, as it did before there was a mode', async () => {
    const host = hostWith({
      record: 'chosen',
      excluded: '[{"plugin":"acme","connection":"east"}]',
      connections: '[{"plugin":"acme","connection":"north"}]',
    });
    draw(host, usage({ used: 0 }), counts({}));

    const east = await ready('East');
    expect(east, 'left out in the other mode, which says nothing here').toHaveAttribute(
      'aria-checked',
      'false',
    );
    expect(switchOf('North')).toHaveAttribute('aria-checked', 'true');

    fireEvent.click(east);

    await waitFor(() => {
      expect(host.commits).toEqual([
        {
          [RECORDED_SETTING]:
            '[{"plugin":"acme","connection":"north"},{"plugin":"acme","connection":"east"}]',
        },
      ]);
    });
  });

  it('keeps a connection that was left out and that no plugin lists now, off, so that it can be turned on again', async () => {
    const host = hostWith({ record: 'all', excluded: '[{"plugin":"acme","connection":"gone"}]' });
    const { container } = draw(host, usage({ used: 0 }), counts({}));

    const gone = await ready('gone of acme');
    expect(gone).toHaveAttribute('aria-checked', 'false');
    expect(screen.getByRole('img', { name: 'Not listed' })).toBeInTheDocument();
    expectNoProse(container);
    fireEvent.click(gone);

    await waitFor(() => {
      expect(host.commits).toEqual([{ [EXCLUDED_SETTING]: '[]' }]);
    });
  });
});

describe('the size of each connection’s history', () => {
  const states = [
    ['within its limit', { used: 400 * MIB, since: NOW - 10 * DAY }, 'within', '400 MiB / 2.0 GiB'],
    [
      'near its limit by its fill',
      { used: 1800 * MIB, since: NOW - 30 * DAY },
      'near',
      '1.8 GiB / 2.0 GiB',
    ],
    [
      'near its limit by the days it would take',
      { used: 1000 * MIB, since: NOW - 10 * DAY },
      'near',
      '1000 MiB / 2.0 GiB',
    ],
    ['at its limit', { used: 2048 * MIB, since: NOW - 30 * DAY }, 'at', '2.0 GiB / 2.0 GiB'],
  ] as const;

  it.each(states)(
    'draws the history %s as a bar, its numbers and its mark, and no sentence',
    async (_name, held, level, numbers) => {
      const { container } = draw(
        hostWith({ record: 'all' }),
        usage({ used: held.used, connected: { east: held.since } }),
        counts({}),
      );

      const size = await waitFor(() => {
        const found = container.querySelector<HTMLElement>('[data-ov-part="size"]');
        expect(found).not.toBeNull();
        return found!;
      });
      expect(size).toHaveAttribute('data-ov-level', level);
      const meter = within(size).getByRole('img', { name: /^Size, / });
      expect(meter).toHaveAccessibleName(expect.stringContaining(numbers));
      expect(meter).toHaveAccessibleName(expect.stringContaining('Near limit'));
      expect(
        meter.querySelectorAll('[data-ov-part="mark"]'),
        'the line where it is near',
      ).toHaveLength(1);
      const marks = container.querySelectorAll('[data-settings-part="usage-mark"]');
      expect(marks).toHaveLength(level === 'within' ? 0 : 1);
      if (level !== 'within') {
        expect(marks[0]).toHaveAccessibleName(level === 'at' ? 'At limit' : 'Near limit');
        expect(marks[0]?.closest('li')).toHaveTextContent('East');
      }

      expectNoProse(container);
      expectTipsAreNames(container);
    },
  );

  it('is marked over its limit when the host says that what is left of the history is live state that the limit never deletes, whatever the fill', async () => {
    const { container } = draw(
      hostWith({ record: 'all' }),
      usage({ used: 100 * MIB, over: true, connected: { east: NOW - 10 * DAY } }),
      counts({}),
    );

    const mark = await waitFor(() => {
      const found = container.querySelector<HTMLElement>('[data-settings-part="usage-mark"]');
      expect(found).not.toBeNull();
      return found!;
    });
    expect(mark).toHaveAccessibleName('Over limit');
    expect(container.querySelector('[data-ov-part="size"]')).toHaveAttribute(
      'data-ov-level',
      'over',
    );
  });

  it('says the days the limit keeps as an estimate, with a name for what it is, once the history holds the days a rate is read from', async () => {
    // 400 MiB over 10 days keeps 51.2 of them.
    const { container } = draw(
      hostWith({ record: 'all' }),
      usage({ used: 400 * MIB, connected: { east: NOW - 10 * DAY } }),
      counts({}),
    );

    const kept = await waitFor(() => {
      const found = container.querySelector<HTMLElement>('[data-ov-part="kept"]');
      expect(found).not.toBeNull();
      return found!;
    });
    expect(kept).toHaveTextContent('~51 d');
    expect(kept.getAttribute('data-ov-tip')).toBe('Days kept');
  });

  it('draws the days of no history that is younger than the least, and only its fill', async () => {
    const { container } = draw(
      hostWith({ record: 'all' }),
      usage({ used: 100 * MIB, connected: { east: NOW - DAY / 2 } }),
      counts({}),
    );

    await waitFor(() => {
      expect(container.querySelector('[data-ov-part="size"]')).not.toBeNull();
    });
    expect(container.querySelector('[data-ov-part="kept"]')).toBeNull();
  });

  it('draws the size as a number alone when the host sets no limit, and a dash for a connection it tells no size of: a limit and a size are never made up', async () => {
    const { container } = draw(
      hostWith({ record: 'all' }),
      usage({ used: 400 * MIB, cap: 0, connected: { east: NOW - 10 * DAY } }),
      counts({}),
    );

    const size = await waitFor(() => {
      const found = container.querySelector<HTMLElement>('[data-ov-part="size"]');
      expect(found).not.toBeNull();
      return found!;
    });
    expect(size).toHaveTextContent('400 MiB');
    expect(within(size).queryByRole('img')).toBeNull();
    const rows = container.querySelectorAll<HTMLElement>('li');
    expect(
      within(rows[2]).getByRole('img', { name: 'Size: Not known' }),
      'North is not connected',
    ).toBeInTheDocument();
  });

  it('draws nothing of the size while the host does not say it, or the whole history is off', async () => {
    const silent = draw(
      hostWith({ record: 'all' }),
      async () => Promise.reject(new Error('UNAVAILABLE')),
      counts({}),
    );
    await ready('East');
    await act(async () => undefined);
    expect(silent.container.querySelector('[data-ov-part="size"]')).toBeNull();
    silent.unmount();

    const asked = vi.fn(usage({ used: 400 * MIB, connected: { east: NOW - 10 * DAY } }));
    const resources = vi.fn(counts({ east: catalogOf(10) }));
    const off = draw(hostWith({ record: 'all', enabled: false }), asked, resources);
    await screen.findByRole('switch', { name: 'Record history of East' });
    await act(async () => undefined);
    expect(off.container.querySelector('[data-ov-part="size"]')).toBeNull();
    expect(off.container.querySelector('[data-ov-part="figures"]')).toBeNull();
    expect(asked, 'while the history is off nothing is asked of it').not.toHaveBeenCalled();
    expect(resources).not.toHaveBeenCalled();
  });

  it('uses the thresholds it names: near at the share of the limit, and near when the limit would be reached within the days', async () => {
    const limit = 240;
    const held = (used: number, since: number) =>
      draw(
        hostWith({ record: 'all' }),
        usage({ used, cap: limit * MIB, connected: { east: since } }),
        counts({}),
      );
    // Short of both: 100 MiB over 10 days keeps 24 days, which leaves 14 of them, and the share is well short.
    const by = held(100 * MIB, NOW - 10 * DAY);
    await waitFor(() => {
      expect(by.container.querySelector('[data-ov-part="size"]')).toHaveAttribute(
        'data-ov-level',
        'near',
      );
    });
    expect(FILLS_WITHIN_DAYS).toBe(14);
    by.unmount();

    const share = held(NEAR_LIMIT * limit * MIB, NOW - DAY);
    await waitFor(() => {
      expect(share.container.querySelector('[data-ov-part="size"]')).toHaveAttribute(
        'data-ov-level',
        'near',
      );
    });
    share.unmount();

    const within = held(NEAR_LIMIT * limit * MIB - 1, NOW - DAY);
    await waitFor(() => {
      expect(within.container.querySelector('[data-ov-part="size"]')).toHaveAttribute(
        'data-ov-level',
        'within',
      );
    });
  });
});

describe('what each connection holds', () => {
  const held = { east: NOON, west: NOON + DAY };

  it('draws the live resources of a connected connection as a bar and a count, since when its history begins, and a dash for what the host does not say', async () => {
    const { container } = draw(
      hostWith({ record: 'all' }),
      usage({ used: 400 * MIB, connected: held }),
      counts({ east: catalogOf(12_480), west: catalogOf(3_100) }),
    );

    await waitFor(() => {
      expect(container.querySelectorAll('[data-ov-part="figures"]')).toHaveLength(3);
    });
    const rows = container.querySelectorAll<HTMLElement>('li');
    const [east, west, north] = [...rows].map((row) =>
      row.querySelector<HTMLElement>('[data-ov-part="figures"]'),
    );
    expect(within(east!).getByRole('img', { name: /^Resources, 12,480/ })).toBeInTheDocument();
    expect(east).toHaveTextContent('Dec 4, 2026');
    expect(within(west!).getByRole('img', { name: /^Resources, 3,100/ })).toBeInTheDocument();
    expect(west).toHaveTextContent('Dec 5, 2026');
    // North is not connected: neither number is known, which is a dash and never zero.
    expect(within(north!).getByRole('img', { name: 'Resources: Not known' })).toBeInTheDocument();
    expect(within(north!).getByRole('img', { name: 'Since: Not known' })).toBeInTheDocument();
    expect(north).not.toHaveTextContent('0');
    // The bars share one scale: the largest count is the whole bar, and the other is its share of it.
    const bar = (row: HTMLElement | null | undefined) =>
      row?.querySelector<HTMLElement>('[aria-label^="Resources"] [data-ov-part="part"]');
    expect(bar(east)?.style.getPropertyValue('--_size')).toBe('100');
    expect(Number(bar(west)?.style.getPropertyValue('--_size'))).toBeCloseTo(
      (3_100 / 12_480) * 100,
      1,
    );
    expect(
      bar(west)?.getAttribute('data-ov-tip'),
      'its tip is its share of all that are counted, in a name',
    ).toBe('Share 20%');
    expectNoProse(container);
    expectTipsAreNames(container);
  });

  it('says a count is a lower bound when the host listed only part of what the connection reaches, and draws a dash for one whose catalog cannot be read', async () => {
    const { container } = draw(
      hostWith({ record: 'all' }),
      usage({ used: 400 * MIB, connected: held }),
      counts({
        east: catalogOf(1_000, { truncated: true }),
        west: catalogOf(300, { partial: true }),
      }),
    );

    await waitFor(() => {
      expect(
        container.querySelector(
          '[data-ov-part="figures"] [role="img"][aria-label^="Resources, 1,000+"]',
        ),
      ).not.toBeNull();
    });
    expect(
      container.querySelector(
        '[data-ov-part="figures"] [role="img"][aria-label^="Resources, 300+"]',
      ),
    ).not.toBeNull();
    expect(screen.queryByRole('img', { name: /^Resources, 0/ })).toBeNull();
  });

  it('draws no figures for a connection that is not recorded: it is left out, and says nothing of what it held', async () => {
    const { container } = draw(
      hostWith({ record: 'all', excluded: '[{"plugin":"acme","connection":"west"}]' }),
      usage({ used: 400 * MIB, connected: held }),
      counts({ east: catalogOf(100), west: catalogOf(100) }),
    );

    await waitFor(() => {
      expect(container.querySelectorAll('[data-ov-part="figures"]').length).toBeGreaterThan(0);
    });
    const west = within(container).getByText('West').closest('li');
    expect(west?.querySelector('[data-ov-part="figures"]')).toBeNull();
  });

  it('asks the host for the catalog of a connection that is connected and nothing for one that is not, and never again for one it counted', async () => {
    const resources = vi.fn(counts({ east: catalogOf(10), west: catalogOf(20) }));
    const access = usage({ used: 400 * MIB, connected: held });
    let changed: () => void = () => undefined;
    const statuses: ConnectionsClient = {
      list: async () => PLUGINS,
      onChanged: (listener) => {
        changed = listener;
        return () => undefined;
      },
    };
    render(
      <GraphHistoryConnections
        level="h3"
        settings={hostWith({ record: 'all' }).client}
        connections={statuses}
        access={access}
        resources={resources}
        now={() => NOW}
      />,
    );

    await waitFor(() => {
      expect(resources).toHaveBeenCalledTimes(2);
    });
    expect(
      resources.mock.calls.map(([plugin, connection]) => `${plugin}/${connection}`).sort(),
    ).toEqual(['acme/east', 'acme/west']);

    act(() => {
      changed();
    });
    await act(async () => undefined);
    await waitFor(() => {
      expect(
        resources.mock.calls.length,
        'a status that changed asks the batch again, and a count it holds is not asked for again',
      ).toBe(4);
    });
  });
});
