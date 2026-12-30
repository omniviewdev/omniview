import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  isPlacementOf,
  PLACEMENTS,
  PLACEMENTS_BY_KIND,
  placementTakes,
  type ActionKind,
  type Placement,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it, vi } from 'vitest';
import {
  CELLS,
  PANELS,
  IN_CONNECTION,
  NAMING_POINTS,
} from '../../../../packages/omniviewdev-runtime/src/ui/extensions/outlets.gen';
// @ts-expect-error The generator is a plain script with no declarations: what it checks is called with what the test reads.
import { readCatalogue } from '../../../../scripts/gen-placements.mjs';
import {
  ExtensionAuthority,
  type ExtensionBinding,
  type ExtensionDemand,
  type ExtensionOutlet,
  type ExtensionSource,
} from './extensionAuthority';
import { menuDestination } from './extensionMenuNavigation';
import { loadExtensionBody } from './extensionRoleLoader';
import { labelsOf, type SlotFacts } from './slotLabels';

// The placement catalogue (`packages/omniviewdev-runtime/src/ui/extensions/placements.v2.json`) is the one place that says which places the host draws what plugins offer, with what limits, which action kinds an offer there may carry, whether it may ask for
// whether it reads links and whether an outlet there has a scope key. `scripts/gen-placements.mjs` writes the two tables that read it, `placements.ts` for the runtime, the packager and this host, and `placements_gen.go` for Go. A file the generator would write differently,
// or a table that says other than the JSON, fails here and in `backend/pkg/plugin/extplace/placements_test.go`. The gates that read the table are tested for every entry of it, so that a placement added to the file is covered without a new test: the authority's and the
// loader's here, the command's in `extensionCommand.test.ts`, the feature's in `extensionFeature.test.ts`, the decoder's in `wire.test.ts` of the runtime, and the builders' types in the author fixture of `v1.test.ts`.

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../..');
const catalogue = JSON.parse(
  readFileSync(
    path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/placements.v2.json'),
    'utf8',
  ),
) as {
  readonly reservedOwners: readonly string[];
  readonly offerOrder: { readonly min: number; readonly max: number; readonly default: number };
  readonly placements: ReadonlyArray<{
    readonly placement: string;
    readonly kind: string;
    readonly hostPoint?: { readonly id: string; readonly protocol: string };
    readonly facts?: Readonly<Record<string, string>>;
    readonly optional?: readonly string[];
    readonly result?: {
      readonly name: string;
      readonly members: Readonly<Record<string, unknown>>;
    };
    readonly actions: readonly string[];
    readonly linked: boolean;
    readonly scoped: boolean;
    readonly caps: {
      readonly surface: number;
      readonly contributor: number;
      readonly edgeWindow: number;
    };
    readonly load: string;
    readonly orderable: boolean;
    readonly hideable: boolean;
  }>;
};

/** Every kind of action: a kind added to the vocabulary is a key here before this file compiles. */
const ACTIONS = Object.keys({
  info: 1,
  openView: 1,
  openLinked: 1,
  command: 1,
  action: 1,
} satisfies Record<ActionKind, 1>) as ActionKind[];

describe('the placement catalogue', () => {
  it('has the generated files it would write: a placement added or a cap changed in the JSON without running scripts/gen-placements.mjs is refused', () => {
    const run = spawnSync(
      process.execPath,
      [path.join(root, 'scripts/gen-placements.mjs'), '--check'],
      { cwd: root, encoding: 'utf8' },
    );
    expect({ status: run.status, stderr: run.stderr }).toEqual({ status: 0, stderr: '' });
  });

  it('is the table the runtime and the authority read, entry for entry and in order', () => {
    expect(Object.keys(PLACEMENTS)).toEqual(catalogue.placements.map((entry) => entry.placement));
    for (const {
      names,
      connection,
      cell,
      panel,
      ...entry
    } of catalogue.placements as ReadonlyArray<
      (typeof catalogue.placements)[number] & {
        readonly names?: string;
        readonly connection?: boolean;
        readonly cell?: Readonly<Record<string, unknown>>;
        readonly panel?: Readonly<Record<string, unknown>>;
      }
    >) {
      const placement = entry.placement as keyof typeof PLACEMENTS;
      expect(PLACEMENTS[placement]).toEqual(entry);
      // What an outlet has is generated apart, for the rules of the tests that ask of it.
      expect([
        NAMING_POINTS.has(`host/${entry.hostPoint?.id ?? placement}`),
        IN_CONNECTION.has(placement),
      ]).toEqual([names !== undefined, connection === true]);
      expect((CELLS as Readonly<Record<string, unknown>>)[entry.hostPoint?.protocol ?? '']).toEqual(
        cell,
      );
      expect(
        (PANELS as Readonly<Record<string, unknown>>)[entry.hostPoint?.protocol ?? ''],
      ).toEqual(panel);
    }
  });

  it('lists the placements of each kind the decoder checks a point against, and nothing a kind does not take', () => {
    for (const [kind, placements] of Object.entries(PLACEMENTS_BY_KIND)) {
      expect(placements).toEqual(
        catalogue.placements.filter((entry) => entry.kind === kind).map((entry) => entry.placement),
      );
    }

    for (const entry of catalogue.placements) {
      for (const kind of Object.keys(PLACEMENTS_BY_KIND) as Array<
        keyof typeof PLACEMENTS_BY_KIND
      >) {
        expect(isPlacementOf(kind, entry.placement)).toBe(entry.kind === kind);
      }
    }

    expect(isPlacementOf('view', 'status-bar')).toBe(false);
    expect(isPlacementOf('view', undefined)).toBe(false);
  });

  it('says that a placement takes the action kinds its entry lists, and no other', () => {
    for (const entry of catalogue.placements) {
      for (const action of ACTIONS) {
        expect(
          placementTakes(entry.placement as Placement, action),
          `${entry.placement} takes ${action}`,
        ).toBe(entry.actions.includes(action));
      }
    }
  });
});

// The placements of the plugins: a point the host declares has no owner plugin to make it, and is held to what the catalogue says of it in wire.test.ts of the runtime and in extensionAuthority.host.test.ts.
type Entry = Exclude<(typeof PLACEMENTS)[Placement], { readonly hostPoint: unknown }>;
const entries = Object.values(PLACEMENTS).filter(
  (entry): entry is Entry => !('hostPoint' in entry),
);

/** The owner's point at a placement and the contributor's offers to it, in the smallest shape of the kind the placement takes. A kind that has no shape here fails tsc. */
function pluginsAt(entry: Entry): {
  readonly owner: ExtensionSource;
  readonly peer: ExtensionSource;
} {
  const definition = { protocol: `owner/${entry.placement}@1`, fields: { tag: 'string' } };
  const read = { id: `owner/${entry.placement}-rows@1`, row: { name: 'string' } };
  const shape = (): {
    readonly point: Record<string, unknown>;
    readonly offers: ReadonlyArray<Record<string, unknown>>;
  } => {
    switch (entry.kind) {
      case 'section': {
        const section = {
          ...definition,
          kind: 'section',
          schema: { label: 'string', value: 'string' },
        };

        return {
          point: section,
          offers: [{ ...section, id: 'card', label: 'Card', requests: ['tag'] }],
        };
      }

      case 'menu': {
        const menu = { ...definition, kind: 'menu' };

        return {
          point: menu,
          offers: [
            { ...menu, id: 'info', label: 'Info', requests: ['tag'], action: { kind: 'info' } },
            { ...menu, id: 'run', label: 'Run', requests: ['tag'], action: { kind: 'command' } },
          ],
        };
      }

      case 'view': {
        // An offer reads links exactly where the catalogue lets its placement.
        const view = { ...definition, kind: 'view' };

        return {
          point: view,
          offers: [
            {
              ...view,
              id: 'tab',
              label: 'Tab',
              requests: ['tag'],
              ...(entry.linked ? { linked: { kinds: ['widgets'] } } : {}),
            },
          ],
        };
      }
    }

    return entry satisfies never;
  };

  const { point, offers } = shape();
  const declared = {
    ...point,
    id: 'where',
    label: 'Where',
    placement: entry.placement,
    contract: { package: '@unit/points', version: '1.0.0', export: 'where' },
  };
  return {
    owner: {
      id: 'owner',
      generation: 'one',
      ordinaryReady: true,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: 'owner',
        points: [declared],
        offers: [],
        bindings: [],
      }),
    },
    peer: {
      id: 'peer',
      generation: 'one',
      ordinaryReady: false,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: 'peer',
        points: [],
        offers,
        bindings: offers.map((offer) => ({ offer: offer.id, target: 'owner/where' })),
      }),
    },
  };
}

/** The outlet a page places at the entry's placement, with the scope key the catalogue says it has. */
const outletAt = (entry: Entry, patch: Partial<ExtensionOutlet> = {}): ExtensionOutlet => ({
  point: 'owner/where',
  owner: 'owner',
  placement: entry.placement,
  ready: true,
  visible: true,
  subject: 'item',
  connection: 'west',
  visit: {},
  ...(entry.scoped ? { scopeKey: 'first' } : {}),
  context: { tag: 'on' },
  ...patch,
});

async function authorityAt(entry: Entry) {
  const { owner, peer } = pluginsAt(entry);
  const authority = new ExtensionAuthority();
  await authority.replaceSources([peer, owner]);
  return authority;
}

/** Each gate is asked for the entry's own placement and for nothing else, so that what it answers is the catalogue's answer for it. */
describe('the authority at each placement of the catalogue', () => {
  it.each(entries)(
    'places an outlet at $placement with a scope key exactly where the catalogue says the placement has one',
    async (entry) => {
      const a = await authorityAt(entry);
      const placed = [undefined, '', 'k', 'x'.repeat(256), 'x'.repeat(257)].map(
        (scopeKey) => a.setPlacement({}, outletAt(entry, { scopeKey })) !== undefined,
      );
      expect(placed).toEqual(
        entry.scoped ? [false, false, true, true, false] : [true, false, false, false, false],
      );
      a.dispose();
    },
  );

  it.each(entries)(
    'applies a menu screen at $placement exactly where the catalogue gives the placement the menu kind',
    async (entry) => {
      const a = await authorityAt(entry);
      const token = a.setPlacement({}, outletAt(entry))!;
      const [binding] = a.eligible(token);
      expect(binding).toBeDefined();
      const screen = () => true;
      expect(a.eligible(token, screen).length > 0).toBe(entry.kind === 'menu');
      expect(a.beginDemand(token, binding, screen) !== undefined).toBe(entry.kind === 'menu');
      expect(a.beginDemand(token, binding)).toBeDefined(); // Where no screen is asked for there is a demand at every placement: the refusal is the screen's.
      a.dispose();
    },
  );

  it.each(entries)(
    'says that the owner of a point at $placement has menu bindings exactly where the catalogue gives the placement the menu kind',
    async (entry) => {
      const a = await authorityAt(entry);
      const notified = vi.fn();
      const stop = a.subscribeMenuBindings('owner', 'one', notified);
      expect(a.hasMenuBindings('owner', 'one')).toBe(entry.kind === 'menu');
      a.setOrdinaryReady('owner', false); // What a menu opening watches is a menu point, and only that.
      expect(notified).toHaveBeenCalledTimes(entry.kind === 'menu' ? 1 : 0);
      stop();
      a.dispose();
    },
  );

  it.each(entries)(
    'gives the native broker the scope of a command at $placement exactly where the catalogue lists the command action',
    async (entry) => {
      const a = await authorityAt(entry);
      const token = a.setPlacement({}, outletAt(entry))!;
      const answers = a.eligible(token).map((binding) => {
        const { declaration } = binding;
        return [
          declaration.kind === 'menu' ? declaration.action.kind : declaration.kind,
          a.commandScope(a.beginDemand(token, binding)!),
        ] as const;
      });
      expect(answers.length).toBeGreaterThan(0);
      for (const [what, scope] of answers) {
        expect(scope, `${entry.placement}: ${what}`).toEqual(
          what === 'command' && placementTakes(entry.placement, 'command')
            ? { subject: 'item', scopeKey: 'first', connection: 'west' }
            : undefined,
        );
      }

      a.dispose();
    },
  );
});

describe('the helpers of a menu at each placement of the catalogue', () => {
  const generations = { ownerGeneration: 'owner-one', contributorGeneration: 'peer-one' };

  it.each(entries)(
    'finds where a menu item at $placement opens a view exactly where the catalogue gives the placement the menu kind',
    (entry) => {
      const menu = {
        ...generations,
        point: 'owner/actions',
        offer: 'peer/open',
        placement: entry.placement,
        declaration: {
          kind: 'menu',
          action: { kind: 'openView', point: 'owner/tabs', offer: 'tab' },
        },
      } as unknown as ExtensionBinding;
      const tab = {
        ...generations,
        point: 'owner/tabs',
        offer: 'peer/tab',
        placement: 'detail-tab',
      } as unknown as ExtensionBinding;
      expect(menuDestination(menu, [tab], 'detail-tab')).toBe(
        entry.kind === 'menu' ? tab : undefined,
      );
    },
  );

  // The view an item of a bar opens is the contributor's own, at the point it names, of the plugin whose sidebar is mounted, as it stands: the owner's load is the sidebar's, so the item's own (the host's) is not held to it, and the contributor's load is.
  it.each(PLACEMENTS_BY_KIND.item)(
    'finds the view that an item at %s opens only at the point it names, of the owner it is told and the contributor of the item, in the load of it that the item is from',
    (placement) => {
      const item = {
        ownerGeneration: 'host-one',
        contributorGeneration: 'peer-one',
        point: 'host/bar',
        offer: 'peer/open',
        placement,
        declaration: {
          kind: 'item',
          action: { kind: 'openView', point: 'owner/side', offer: 'tools' },
        },
      } as unknown as ExtensionBinding;
      const view = (change: Record<string, unknown> = {}) =>
        ({
          ownerGeneration: 'owner-two',
          contributorGeneration: 'peer-one',
          point: 'owner/side',
          offer: 'peer/tools',
          placement: 'sidebar',
          ...change,
        }) as unknown as ExtensionBinding;
      const found = view();
      expect(
        menuDestination(item, [view({ offer: 'peer/other' }), found], 'sidebar', 'owner'),
      ).toBe(found);
      expect(menuDestination(item, [found], 'sidebar', 'other')).toBeUndefined();
      expect(
        menuDestination(item, [view({ point: 'owner/elsewhere' })], 'sidebar', 'owner'),
      ).toBeUndefined();
      expect(
        menuDestination(item, [view({ offer: 'rival/tools' })], 'sidebar', 'owner'),
      ).toBeUndefined();
      expect(
        menuDestination(item, [view({ contributorGeneration: 'peer-two' })], 'sidebar', 'owner'),
      ).toBeUndefined();
      expect(
        menuDestination(item, [view({ placement: 'detail-tab' })], 'sidebar', 'owner'),
      ).toBeUndefined();
      const info = {
        ...item,
        declaration: { kind: 'item', action: { kind: 'info' } },
      } as unknown as ExtensionBinding;
      expect(menuDestination(info, [found], 'sidebar', 'owner')).toBeUndefined();
      const plain = { ...item, declaration: { kind: 'item' } } as unknown as ExtensionBinding;
      expect(menuDestination(plain, [found], 'sidebar', 'owner')).toBeUndefined();
    },
  );

  it.each(entries)(
    'labels the menu points of a plugin that declares a point at $placement exactly where the catalogue gives the placement the menu kind',
    (entry) => {
      const point = {
        point: 'owner/where',
        owner: 'owner',
        label: 'Where',
        placement: entry.placement,
        kind: entry.kind,
        protocol: 'owner/p@1',
        fields: [],
        entries: [],
      };
      const facts = {
        live: new Map(),
        catalogue: { points: [point] },
        name: (plugin: string) => plugin,
      } as unknown as SlotFacts;
      expect(labelsOf('owner', facts).map((label) => label.state)).toEqual(
        entry.kind === 'menu' ? ['empty'] : ['undeclared'],
      );
    },
  );
});

describe('the Body loader', () => {
  // It is asked before anything is read: past its gate the first thing it does is ask the authority whether the demand still stands, and this one's answer is that it was asked.
  const WENT_ON = new Error('went on');
  const asked = {
    current: () => {
      throw WENT_ON;
    },
  } as unknown as ExtensionAuthority;
  const demandAt = (placement: Placement, declaration: Record<string, unknown>) =>
    ({
      binding: { placement, declaration },
      signal: new AbortController().signal,
    }) as unknown as ExtensionDemand;

  it.each(entries.filter((entry) => entry.kind === 'view'))(
    'refuses a view at $placement that reads links exactly where the catalogue gives the placement none',
    async (entry) => {
      const { placement } = entry;
      const shapes = [
        ['reads none', demandAt(placement, { kind: 'view' }), true],
        [
          'reads links',
          demandAt(placement, { kind: 'view', linked: { kinds: ['widgets'] } }),
          entry.linked,
        ],
      ] as const;
      for (const [what, demand, loads] of shapes) {
        const outcome = expect(
          loadExtensionBody(asked, demand, placement),
          `${placement}: a view that ${what}`,
        ).rejects;
        await (loads ? outcome.toBe(WENT_ON) : outcome.toThrow('Extension unavailable'));
      }
    },
  );

  it.each(entries.filter((entry) => entry.kind === 'view'))(
    'refuses what is not a view, and a view of another placement, at $placement',
    async (entry) => {
      const { placement } = entry;
      await expect(
        loadExtensionBody(
          asked,
          demandAt(placement, { kind: 'menu', action: { kind: 'info' } }),
          placement,
        ),
      ).rejects.toThrow('Extension unavailable');
      await expect(
        loadExtensionBody(asked, demandAt(placement, { kind: 'section' }), placement),
      ).rejects.toThrow('Extension unavailable');
      const other = entries.find(
        (candidate) => candidate.kind === 'view' && candidate.placement !== placement,
      );
      if (other) {
        await expect(
          loadExtensionBody(asked, demandAt(other.placement, { kind: 'view' }), placement),
        ).rejects.toThrow('Extension unavailable');
      }
    },
  );
});

describe('the generator', () => {
  type Catalogue = {
    readonly schemaVersion: number;
    readonly placements: ReadonlyArray<Record<string, unknown>>;
  };
  const added = (change: Record<string, unknown>): Catalogue => {
    const document = JSON.parse(
      readFileSync(
        path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/placements.v2.json'),
        'utf8',
      ),
    ) as Catalogue;
    const sidebar = document.placements.find((entry) => entry.placement === 'sidebar')!;
    return {
      ...document,
      placements: [...document.placements, { ...sidebar, placement: 'added', ...change }],
    };
  };

  it('reads the catalogue, and a placement added with all of its facts', () => {
    expect(readCatalogue(added({})).placements).toHaveLength(catalogue.placements.length + 1);
  });

  // A host point is another entry of the same catalogue, with what an owner's placement has not: the protocol it publishes, its facts and its result, all of them or none.
  const hostAdded = (change: Record<string, unknown>): Catalogue => {
    const document = JSON.parse(
      readFileSync(
        path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/placements.v2.json'),
        'utf8',
      ),
    ) as Catalogue;
    const bar = document.placements.find((entry) => entry.placement === 'status-bar')!;
    const result = { name: 'AddedV1', members: { text: { type: 'text', max: 8 } } };
    return {
      ...document,
      placements: [
        ...document.placements,
        {
          ...bar,
          placement: 'added',
          hostPoint: { id: 'added', protocol: 'host/added-item@1' },
          result,
          ...change,
        },
      ],
    };
  };

  it('reads a host point added with all of what a host point has', () => {
    expect(readCatalogue(hostAdded({})).placements).toHaveLength(catalogue.placements.length + 1);
  });

  it.each(['hostPoint', 'facts', 'optional', 'result'])(
    "refuses a host point that is added without its %s, and an owner's placement that has it",
    (member) => {
      const index = catalogue.placements.length;
      const document = hostAdded({});
      const refused = Object.fromEntries(
        Object.entries(document.placements[index]).filter(([key]) => key !== member),
      );
      expect(() =>
        readCatalogue({
          ...document,
          placements: [...document.placements.slice(0, index), refused],
        }),
      ).toThrow(`placements.v2.json placements[${String(index)}].${member}: expected this member`);
      expect(() => readCatalogue(added({ [member]: document.placements[index][member] }))).toThrow(
        `placements.v2.json placements[${String(index)}]`,
      );
    },
  );

  it.each([
    [
      'a result on a kind that answers none',
      { kind: 'view', actions: [] },
      'result',
      'no such member',
    ],
    [
      'a point that another has',
      { hostPoint: { id: 'status-bar', protocol: 'host/added-item@1' } },
      'hostPoint.id',
      'one host point for "status-bar"',
    ],
    [
      'a protocol that another publishes',
      { hostPoint: { id: 'added', protocol: 'host/status-item@1' } },
      'hostPoint.protocol',
      'one host point for "host/status-item@1"',
    ],
    [
      'a protocol of another owner',
      { hostPoint: { id: 'added', protocol: 'owner/added-item@1' } },
      'hostPoint.protocol',
      'a host/name@major protocol id',
    ],
    [
      'a protocol with no major',
      { hostPoint: { id: 'added', protocol: 'host/added-item' } },
      'hostPoint.protocol',
      'a host/name@major protocol id',
    ],
    [
      'a fact of another type',
      { facts: { plugin: 'boolean' } },
      'facts.plugin',
      'a fact name in camelCase with a type of string, number, list',
    ],
    [
      'an optional fact it does not have',
      { optional: ['absent'] },
      'optional',
      'a list of distinct facts of this point',
    ],
    [
      'a result of a name that another has',
      { result: { name: 'ItemV1', members: { text: { type: 'text', max: 8 } } } },
      'result.name',
      'one result named "ItemV1"',
    ],
    [
      'a result with no member',
      { result: { name: 'AddedV1', members: {} } },
      'result.members',
      'a non-empty object of members',
    ],
    [
      'a member of a type there is not',
      { result: { name: 'AddedV1', members: { text: { type: 'date' } } } },
      'result.members.text.type',
      'one of text, whole, flag, or a vocabulary',
    ],
    [
      "a vocabulary that is not the host's",
      { result: { name: 'AddedV1', members: { text: { vocabulary: 'colour' } } } },
      'result.members.text.vocabulary',
      'one of icon, tone',
    ],
    [
      'a text with no bound',
      { result: { name: 'AddedV1', members: { text: { type: 'text' } } } },
      'result.members.text.max',
      'this member',
    ],
    [
      'a whole number with bounds the wrong way round',
      { result: { name: 'AddedV1', members: { count: { type: 'whole', min: 9, max: 1 } } } },
      'result.members.count.min',
      'a whole number from 0 to max',
    ],
  ])('refuses a host point with %s', (_what, change, member, expected) => {
    const index = catalogue.placements.length;
    expect(() => readCatalogue(hostAdded(change))).toThrow(
      `placements.v2.json placements[${String(index)}].${member}: expected ${expected}`,
    );
  });

  /** The catalogue with one more host point, which is a column's entry under another id with what a test changes. */
  const cellAdded = (change: Record<string, unknown>): Catalogue => {
    const document = JSON.parse(
      readFileSync(
        path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/placements.v2.json'),
        'utf8',
      ),
    ) as Catalogue;
    const column = document.placements.find((entry) => entry.placement === 'list-column')!;
    return {
      ...document,
      placements: [
        ...document.placements,
        {
          ...column,
          placement: 'added',
          hostPoint: { id: 'added', protocol: 'host/added-cell@1' },
          ...change,
        },
      ],
    };
  };

  it.each([
    [
      'an action of a kind with no action',
      { actions: ['info'] },
      'actions',
      'an empty list: an offer of kind cell has no action',
    ],
    [
      'a result, which only an item answers',
      { result: { name: 'AddedV1', members: { text: { type: 'text', max: 8 } } } },
      'result',
      'no such member',
    ],
    [
      'no header bound',
      { cell: { label: 0, sources: ['label'], widths: ['wide'] } },
      'cell.label',
      'a whole number of at least 1',
    ],
    [
      'no source',
      { cell: { label: 8, sources: [], widths: ['wide'] } },
      'cell.sources',
      'a non-empty list of distinct sources',
    ],
    [
      'a source there is not',
      { cell: { label: 8, sources: ['field'], widths: ['wide'] } },
      'cell.sources',
      'a non-empty list of distinct sources',
    ],
    [
      'widths that are no list of words',
      { cell: { label: 8, sources: ['label'], widths: [88] } },
      'cell.widths',
      'a list of distinct widths',
    ],
    [
      'no width',
      { cell: { label: 8, sources: ['label'], widths: [] } },
      'cell.widths',
      'a non-empty list of widths',
    ],
  ])('refuses a cell with %s', (_what, change, member, expected) => {
    expect(readCatalogue(cellAdded({})).placements).toHaveLength(catalogue.placements.length + 1);
    expect(() => readCatalogue(cellAdded(change))).toThrow(
      `placements.v2.json placements[${String(catalogue.placements.length)}].${member}: expected ${expected}`,
    );
  });

  it('refuses a catalogue whose reserved owners leave the host out, whose order range does not hold its default, or that has a member it does not know', () => {
    const document = hostAdded({}) as Catalogue & Record<string, unknown>;
    expect(() => readCatalogue({ ...document, reservedOwners: ['visuals'] })).toThrow(
      'placements.v2.json reservedOwners: expected a list that holds "host", the owner of every host point',
    );
    expect(() => readCatalogue({ ...document, reservedOwners: ['host', 'host'] })).toThrow(
      'placements.v2.json reservedOwners: expected a list of distinct owner ids',
    );
    expect(() =>
      readCatalogue({ ...document, offerOrder: { min: 0, max: 100, default: 101 } }),
    ).toThrow(
      'placements.v2.json offerOrder: expected whole numbers with min at most default at most max',
    );
    expect(() => readCatalogue({ ...document, offerOrder: { min: 0, max: 100 } })).toThrow(
      'placements.v2.json offerOrder.default: expected this member',
    );
    expect(() => readCatalogue({ ...document, extra: 1 })).toThrow(
      'placements.v2.json the document.extra: expected no such member',
    );
  });

  it.each(['actions', 'linked', 'scoped'])(
    'refuses a placement that is added without its %s: a fact nobody wrote is not read as the one that holds',
    (member) => {
      const index = catalogue.placements.length;
      const document = added({});
      const refused = Object.fromEntries(
        Object.entries(document.placements[index]).filter(([key]) => key !== member),
      );
      expect(() =>
        readCatalogue({
          ...document,
          placements: [...document.placements.slice(0, index), refused],
        }),
      ).toThrow(`placements.v2.json placements[${String(index)}].${member}: expected this member`);
    },
  );

  it.each([
    [
      'an action that is not one of the five',
      { actions: ['run'] },
      'actions',
      'a list of distinct action kinds, each one of info, openView, openLinked, command, action',
    ],
    [
      'an action twice',
      { kind: 'menu', actions: ['info', 'info'] },
      'actions',
      'a list of distinct action kinds, each one of info, openView, openLinked, command, action',
    ],
    [
      'actions that are no list',
      { kind: 'menu', actions: 'info' },
      'actions',
      'a list of distinct action kinds, each one of info, openView, openLinked, command, action',
    ],
    [
      'an action on an offer that has none',
      { kind: 'view', actions: ['info'] },
      'actions',
      'an empty list: an offer of kind view has no action',
    ],
    ['a linked that is no boolean', { linked: 'yes' }, 'linked', 'true or false'],
    ['a scope key that is no boolean', { scoped: 0 }, 'scoped', 'true or false'],
    [
      'links on an offer that is no view and no section',
      { kind: 'menu', linked: true },
      'linked',
      'false: only a view or a section reads links, and this one is of kind menu',
    ],
  ])('refuses %s', (_what, change, member, expected) => {
    const index = catalogue.placements.length;
    expect(() => readCatalogue(added(change))).toThrow(
      `placements.v2.json placements[${String(index)}].${member}: expected ${expected}`,
    );
  });
});
