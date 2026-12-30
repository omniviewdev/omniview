import { describe, expect, it } from 'vitest';
import type {
  ContributionV1,
  ListPageDefinition,
  PageV1,
  PanelV1,
  ScopeDimensionV1,
  ShellTreeNode,
  SidebarNodeV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import {
  admit,
  liveProblems,
  paneHeader,
  openable,
  readNodes,
  readPanes,
  readTree,
  unconnected,
  CONTRIBUTION_EXPORT_V1,
} from './admit.js';

// Admission reads what a bundle hands the host as `unknown`. Each test breaks one thing in an otherwise good contribution, and the problem must name it:
// that is what a plugin author reads in the log. The names are invented (Acme, widgets); the host knows no plugin.

type Loose = Record<string, unknown>;

const definition = (patch: Loose = {}): Loose => ({
  title: 'Widgets',
  nouns: { one: 'Widget', other: 'Widgets' },
  columns: [{ id: 'name' }],
  lines: 1,
  getRowKey: () => 'k',
  searchText: () => 't',
  ...patch,
});

const page = (patch: Loose = {}): Loose => ({
  kind: 'list',
  definition: definition(),
  usePage: () => ({}),
  ...patch,
});

const sidebar = (patch: Loose = {}): Loose => ({
  label: 'Acme navigation',
  title: 'Acme',
  nodes: [
    {
      id: 'group',
      label: 'Group',
      icon: 'layers',
      children: [{ id: 'widgets', label: 'Widgets', icon: 'box', count: 3 }],
    },
  ],
  useNodes: () => undefined,
  ...patch,
});

/** A good contribution, with `patch` laid over its top-level fields. */
const contribution = (patch: Loose = {}): Loose => ({
  plugin: { name: 'Acme', accent: 'blue' },
  rail: true,
  sidebar: sidebar(),
  pages: { widgets: page() },
  home: 'widgets',
  ...patch,
});

const exportsOf = (value: unknown): Loose => ({ [CONTRIBUTION_EXPORT_V1]: value });

const problemsOf = (value: Loose): readonly string[] => {
  const admission = admit(exportsOf(value));
  return admission.ok ? [] : admission.problems;
};

describe('admit', () => {
  it("admits a good contribution and hands back its members, with the host's own copy of the pages", () => {
    const value = contribution();
    const admission = admit(exportsOf(value));

    expect(admission.ok).toBe(true);
    expect(admission.ok && admission.contribution).toEqual(value);
    expect(admission.ok && admission.contribution.sidebar).toBe(value.sidebar);
    expect(admission.ok && admission.contribution.pages).not.toBe(value.pages);
  });

  it('admits a contribution with the fewest fields: no rail, no accent, no hook', () => {
    const { rail: _rail, ...rest } = contribution({
      plugin: { name: 'Acme' },
      sidebar: sidebar({ useNodes: undefined }),
    });

    expect(admit(exportsOf(rest)).ok).toBe(true);
  });

  it('refuses a bundle that exports no contribution of this version, and names the export', () => {
    expect(admit({ plugin: {} })).toEqual({
      ok: false,
      problems: ['the bundle exports no contributionV1'],
    });
    expect(admit(undefined)).toEqual({
      ok: false,
      problems: ['the bundle exports no contributionV1'],
    });
    expect(admit(exportsOf('text'))).toEqual({
      ok: false,
      problems: ['contributionV1 is not an object'],
    });
  });

  it.each([
    [
      'a plugin without a name',
      contribution({ plugin: { name: ' ' } }),
      'plugin.name is not a non-empty string',
    ],
    [
      'a colour the shell does not have',
      contribution({ plugin: { name: 'Acme', accent: 'chartreuse' } }),
      'plugin.accent "chartreuse" is not one of the shell\'s colours',
    ],
    [
      'a rail that is not an entry',
      contribution({ rail: 1 }),
      'rail is neither absent, true, nor an entry',
    ],
    [
      'a sidebar without a title',
      contribution({ sidebar: sidebar({ title: '' }) }),
      'sidebar needs a label and a title',
    ],
    [
      'a hook of panes that is not a function',
      contribution({ sidebar: sidebar({ usePanes: [] }) }),
      'sidebar.usePanes is not a function',
    ],
    [
      'a sidebar hook that is not a function',
      contribution({ sidebar: sidebar({ useNodes: 'yes' }) }),
      'sidebar.useNodes is not a function',
    ],
    [
      'a sidebar facts hook that is not a function',
      contribution({ sidebar: sidebar({ outlet: 'tools', useOutletContext: 'yes' }) }),
      'sidebar.useOutletContext is not a function',
    ],
    [
      'a sidebar naming another owner’s point',
      contribution({ sidebar: sidebar({ outlet: 'peer/tools' }) }),
      'sidebar.outlet is not a local extension point ID',
    ],
    [
      'a home that is not a page',
      contribution({ home: 'gadgets' }),
      'home "gadgets" is not one of the pages',
    ],
    ['no pages', contribution({ pages: {} }), 'pages is not an object with a page in it'],
    [
      'a page without a data hook',
      contribution({ pages: { widgets: page({ usePage: undefined }) } }),
      'pages.widgets.usePage is not a function',
    ],
    [
      'a page without a title',
      contribution({ pages: { widgets: page({ definition: definition({ title: '' }) }) } }),
      'pages.widgets.definition.title is not a non-empty string',
    ],
    [
      'a page without nouns',
      contribution({
        pages: { widgets: page({ definition: definition({ nouns: { one: 'Widget' } }) }) },
      }),
      'pages.widgets.definition.nouns needs "one" and "other"',
    ],
    [
      'a page without columns',
      contribution({ pages: { widgets: page({ definition: definition({ columns: [] }) }) } }),
      'pages.widgets.definition.columns is not a list with a column in it',
    ],
    [
      'a page with three lines to a row',
      contribution({ pages: { widgets: page({ definition: definition({ lines: 3 }) }) } }),
      'pages.widgets.definition.lines is not 1 or 2',
    ],
    [
      'a page without a row key',
      contribution({
        pages: { widgets: page({ definition: definition({ getRowKey: undefined }) }) },
      }),
      'pages.widgets.definition needs getRowKey and searchText functions',
    ],
    [
      'a page whose row menu is not a function',
      contribution({ pages: { widgets: page({ definition: definition({ rowMenu: [] }) }) } }),
      'pages.widgets.definition.rowMenu is not a function',
    ],
    [
      'a page whose row outlet is not a function',
      contribution({
        pages: { widgets: page({ definition: definition({ rowOutlet: { point: 'actions' } }) }) },
      }),
      'pages.widgets.definition.rowOutlet is not a function',
    ],
    [
      'a page whose row detail is not a function',
      contribution({
        pages: { widgets: page({ definition: definition({ rowDetail: { page: 'widget' } }) }) },
      }),
      'pages.widgets.definition.rowDetail is not a function',
    ],
    [
      'a page whose row label is not a function',
      contribution({ pages: { widgets: page({ definition: definition({ rowLabel: 'name' }) }) } }),
      'pages.widgets.definition.rowLabel is not a function',
    ],
  ])('refuses %s', (_name, value, expected) => {
    expect(problemsOf(value)).toContain(expected);
  });

  it('refuses a sidebar entry that opens no page: a stub entry is not shipped', () => {
    const value = contribution({
      sidebar: sidebar({ nodes: [{ id: 'orphan', label: 'Orphan', icon: 'box' }] }),
    });

    expect(problemsOf(value)).toContain('the sidebar entry "orphan" opens no page');
  });

  describe('more trees under the main one (`sidebar.panes`)', () => {
    const pane = (change: Readonly<Record<string, unknown>> = {}) => ({
      id: 'parts',
      title: 'Parts',
      icon: 'box',
      nodes: [{ id: 'all-parts', label: 'All parts', icon: 'box', page: 'widgets' }],
      ...change,
    });
    const problems = (...panes: readonly unknown[]) =>
      problemsOf(contribution({ sidebar: sidebar({ panes }) }));

    it('admits two, with their hooks, a size and a closed start', () => {
      const panes = [
        pane(),
        pane({
          id: 'orders-2',
          title: 'Orders',
          size: 25,
          collapsed: true,
          useTree: () => ({ state: 'loading' }),
          useHeader: () => undefined,
          nodes: undefined,
        }),
      ];
      expect(
        admit({ contributionV1: contribution({ sidebar: sidebar({ panes }) }) }),
      ).toMatchObject({ ok: true });
    });

    it('refuses a third, by name', () => {
      // How many are drawn is the host's to say, and refuses nobody.
      expect(
        problems(
          ...Array.from({ length: 20 }, (_, at) => pane({ id: `Parts of ${String(at)}/ü` })),
        ),
      ).toEqual([]);
      expect(problemsOf(contribution({ sidebar: sidebar({ panes: {} }) }))).toEqual([
        'sidebar.panes is not a list',
      ]);
    });

    it.each([
      [
        'an empty id',
        { id: ' ' },
        'sidebar.panes[0].id is not a non-empty string of at most 128 characters',
      ],
      [
        'an id that is too long',
        { id: 'p'.repeat(129) },
        'sidebar.panes[0].id is not a non-empty string of at most 128 characters',
      ],
      [
        "the host's name for the main tree",
        { id: 'main' },
        'sidebar.panes[0].id "main" is the main tree\'s',
      ],
      ['no title', { title: ' ' }, 'sidebar.panes[0].title is not a non-empty string'],
      ['no icon', { icon: undefined }, 'sidebar.panes[0].icon is not a glyph name'],
      [
        'an icon the window has no glyph for',
        { icon: 'no-such-glyph' },
        'sidebar.panes[0].icon is not a glyph name',
      ],
      ['a visual that is no key', { visual: 4 }, 'sidebar.panes[0].visual is not a visual key'],
      [
        'a hook that is not a function',
        { useTree: [] },
        'sidebar.panes[0].useTree is not a function',
      ],
      [
        'a header hook that is not a function',
        { useHeader: {} },
        'sidebar.panes[0].useHeader is not a function',
      ],
      [
        'a size out of its range',
        { size: 101 },
        'sidebar.panes[0].size is not a number from 25 to 100',
      ],
      [
        'a start that is not `true`',
        { collapsed: false },
        'sidebar.panes[0].collapsed is neither absent nor true',
      ],
      [
        'neither nodes nor a hook',
        { nodes: undefined },
        'sidebar.panes[0] has neither nodes nor useTree',
      ],
      ['nodes that are no list', { nodes: {} }, 'sidebar.panes[0].nodes is not a list'],
    ])('refuses a pane with %s', (_name, change, expected) => {
      expect(problems(pane(change))).toEqual([expected]);
    });

    it('refuses two panes of one id, and a node id that its own tree has already', () => {
      expect(problems(pane(), pane({ nodes: [] }))).toEqual([
        'sidebar.panes[1].id "parts" is used twice',
      ]);
      const widgets = { id: 'widgets', label: 'Widgets', icon: 'box' };
      expect(problems(pane({ nodes: [widgets] }))).toEqual([]);
      expect(problems(pane({ nodes: [widgets, widgets] }))).toEqual([
        'sidebar.panes[0].nodes[1].id "widgets" is used twice',
      ]);
    });

    it('refuses an entry of a pane that opens no page', () => {
      expect(problems(pane({ nodes: [{ id: 'orphan', label: 'Orphan', icon: 'box' }] }))).toEqual([
        'the sidebar entry "orphan" opens no page',
      ]);
    });
  });

  describe("what a pane's header hook answered (`paneHeader`)", () => {
    const { pages } = contribution() as { readonly pages: Readonly<Record<string, unknown>> };

    it('keeps the status and the actions the window can draw, and drops the rest', () => {
      const onSelect = () => undefined;
      const add = {
        id: 'add',
        label: 'Add',
        icon: 'plus',
        page: 'widgets',
        params: { kept: 'Yes' },
      };
      const run = {
        id: 'run',
        label: 'Run',
        icon: 'box',
        onSelect,
        busy: true,
        disabledReason: 'Not now',
      };
      const answer = {
        status: { role: 'error', label: '2 failed' },
        actions: [
          add,
          run,
          { ...add },
          { ...add, id: 'gone', page: 'nowhere' },
          { ...run, id: 'dumb', onSelect: undefined },
          { ...run, id: 'both', page: 'widgets' },
          { ...run, id: 'plain', label: '' },
          null,
        ],
      };
      expect(paneHeader(answer, pages)).toMatchObject({
        status: answer.status,
        actions: [add, run],
      });
    });

    it('drops an action the window could not draw: an unknown glyph, or a reason that is no text', () => {
      const good = { id: 'good', label: 'Good', icon: 'plus', onSelect: () => undefined };
      const actions = [
        { ...good, id: 'glyph', icon: 'no-such-glyph' },
        { ...good, id: 'reason', disabledReason: 4 },
        { ...good, id: 'object', disabledReason: {} },
        good,
      ];
      expect(paneHeader({ actions }, pages).actions).toEqual([good]);
    });

    it.each([undefined, null, 'x', { status: { role: 'broken', label: 'x' }, actions: 'none' }])(
      'is nothing for %j',
      (answer) => {
        expect(paneHeader(answer, pages)).toMatchObject({ status: undefined, actions: [] });
      },
    );
  });

  it('refuses two nodes with one id, and a node with no label or icon', () => {
    const value = contribution({
      sidebar: sidebar({
        nodes: [
          { id: 'widgets', label: 'Widgets', icon: 'box' },
          { id: 'widgets', label: '', icon: '' },
        ],
      }),
    });

    expect(problemsOf(value)).toEqual(
      expect.arrayContaining([
        'sidebar.nodes[1].id "widgets" is used twice',
        'sidebar.nodes[1].label is not a non-empty string',
        'sidebar.nodes[1].icon is not a glyph name',
      ]),
    );
  });

  // An entry's visual (the visual engine): the key of what the window's visual store draws it as, a type's, a connection's or a folder's, with its icon standing in. A key the store does not know draws the icon, so admission
  // checks the shape only: one of the four kinds, on one line, bounded.
  it('admits an entry whose visual is a key of the store, and refuses one that is not', () => {
    const drawn = (visual: unknown) =>
      contribution({
        sidebar: sidebar({ nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box', visual }] }),
      });
    for (const visual of [
      'type:acme/widgets',
      'conn:acme/north',
      'folder:acme/prod',
      'res:["omniview.address.v1","acme","a","widgets",[],"w"]',
    ]) {
      expect(problemsOf(drawn(visual)), visual).toEqual([]);
    }

    for (const visual of [
      'widgets',
      'type:',
      'type:acme/\nwidgets',
      42,
      `type:${'x'.repeat(8200)}`,
    ]) {
      expect(problemsOf(drawn(visual)), String(visual).slice(0, 20)).toEqual([
        'sidebar.nodes[0].visual is not a visual key',
      ]);
    }
  });

  it('refuses a detail page tile whose type is not the key of a type', () => {
    const detail = (type: unknown) =>
      contribution({
        pages: {
          widgets: page(),
          widget: {
            kind: 'detail',
            resourceType: 'type:acme/widgets',
            definition: {
              kind: 'Widget',
              tile: { icon: 'box', type },
              identity: { name: 'name' },
              tabs: [{ id: 'overview', label: 'Overview' }],
            },
            usePage: () => ({}),
          },
        },
      });
    expect(problemsOf(detail('type:acme/widgets'))).toEqual([]);
    expect(problemsOf(detail('conn:acme/north'))).toEqual([
      'pages.widget.definition.tile.type is not the key of a type (type:<provider>/<type>)',
    ]);
  });

  // The count of an entry (Q2a, a minor addition to version 1, decided on the terms the contract's own comment gives): a plain number as it always was, an approximate count, and `null` for an entry that
  // has a count slot and no number yet. Each is admitted in the static skeleton, where a bundle's sidebar is read before it runs; a host that predates the last two refuses them by name, for it
  // reads a count as a number only, and so never draws a count of a shape it does not know.
  it.each([
    ['a number', 3],
    ['zero', 0],
    ['an approximate count', { value: 326, approximate: true }],
    ['a slot with no number yet', null],
  ])('admits %s as the count of an entry', (_name, count) => {
    const value = contribution({
      sidebar: sidebar({ nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box', count }] }),
    });

    expect(problemsOf(value)).toEqual([]);
  });

  it.each([
    ['a text', '3'],
    ['a boolean', true],
    ['a list', [3]],
    ['an object with no value', { approximate: true }],
    ['an approximate count whose value is not a number', { value: '3', approximate: true }],
    ['a count that says it is not approximate', { value: 3, approximate: false }],
    ['a count that does not say whether it is approximate', { value: 3 }],
  ])('refuses %s as the count of an entry, and says what a count may be', (_name, count) => {
    const value = contribution({
      sidebar: sidebar({ nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box', count }] }),
    });

    expect(problemsOf(value)).toContain(
      'sidebar.nodes[0].count is not a number, null, or { value, approximate: true }',
    );
  });

  // What a leaf opens and how a row is dressed (KL5, a minor addition to version 1, on the terms the contract's own comment gives): the skeleton is read before the bundle runs, so an entry that names another page than its id, parameters to open it with or a connection,
  // and a row with a badge and a colour, are held to their rules here, in the words `sidebarTargets.ts` says them in; a host that predates the members refuses an entry that is no page's id by the sentence it always had.
  it('admits the entries of a skeleton that open a page with parameters or a connection, and rows with a badge and a colour; refuses the page an entry names when the plugin has none, and a member that is not valid, each by the sentence that names it', () => {
    const recent = {
      id: 'recent',
      label: 'Recent',
      icon: 'box',
      page: 'widgets',
      params: { filter: 'recent' },
      status: { role: 'attention', label: 'Needs sign-in' },
      tone: 'amber',
    };
    const nodes = [
      { id: 'widgets', label: 'Widgets', icon: 'box' },
      recent,
      { id: 'north', label: 'north', icon: 'server', connection: 'north-1' },
    ];

    expect(problemsOf(contribution({ sidebar: sidebar({ nodes }) }))).toEqual([]);
    expect(
      problemsOf(contribution({ sidebar: sidebar({ nodes: [{ ...recent, page: 'landing' }] }) })),
    ).toEqual(['the sidebar entry "recent" opens no page "landing"']);
    expect(
      problemsOf(
        contribution({
          sidebar: sidebar({ nodes: [{ ...recent, params: 'filter=recent', tone: 'magenta' }] }),
        }),
      ),
    ).toEqual([
      "sidebar.nodes[0].tone is not a colour of the kit's data palette: blue, green, amber, red, purple, cyan, gray",
      'sidebar.nodes[0].params is not an object of text values',
    ]);
  });

  it('admits a contribution written before the count had these shapes: a plain number on an entry, a hook that reads only the context every hook gets', () => {
    // The bundle an older plugin ships: numbers only, and a sidebar hook of one parameter that knows nothing of the open groups.
    const older = contribution({
      sidebar: {
        label: 'Acme navigation',
        title: 'Acme',
        nodes: [
          {
            id: 'group',
            label: 'Group',
            icon: 'layers',
            children: [{ id: 'widgets', label: 'Widgets', icon: 'box', count: 3 }],
          },
        ],
        useNodes: (context: { readonly plugin: string }) =>
          context.plugin === '' ? undefined : [],
      },
    });

    expect(problemsOf(older)).toEqual([]);
  });

  it('reports at most eight problems, enough to fix a bundle', () => {
    const admission = admit(
      exportsOf({
        plugin: {},
        sidebar: { nodes: Array.from({ length: 30 }, () => ({})) },
        pages: {},
        home: 1,
      }),
    );

    expect(!admission.ok && admission.problems).toHaveLength(8);
  });

  it("refuses a page keyed $home, the id the host reads as the plugin's home page: such a page could not be opened", () => {
    expect(problemsOf(contribution({ pages: { widgets: page(), $home: page() } }))).toEqual([
      'pages.$home is reserved for the home page of the plugin',
    ]);
  });
});

describe('admit: plugin status refinements', () => {
  const refinement = {
    owner: 'acme',
    id: 'status-stalled',
    refines: 'status-error',
    defaults: { dark: '#E28ABD', light: '#944173FF' },
  };
  const withRefinements = (statusRefinements: unknown) =>
    exportsOf(contribution({ statusRefinements }));

  it('admits distinct local ids, with or without scheme defaults', () => {
    const result = admit(
      withRefinements([refinement, { owner: 'acme', id: 'offline', refines: 'status-stopped' }]),
      'acme',
    );
    expect(result.ok).toBe(true);
  });

  it.each([
    ['an object instead of a list', { stalled: refinement }],
    [
      'more than 64 declarations',
      Array.from({ length: 65 }, (_, index) => ({ ...refinement, id: `status-${String(index)}` })),
    ],
    ['a sparse list', Array<unknown>(1)],
    ['a non-object declaration', [null]],
    ['an owner outside the plugin ID grammar', [{ ...refinement, owner: 'acme.dev' }]],
    ['an id containing an owner', [{ ...refinement, id: 'acme.status-stalled' }]],
    ['an id with a trailing line break', [{ ...refinement, id: 'status-stalled\n' }]],
    ['an id exceeding 64 characters', [{ ...refinement, id: `x${'y'.repeat(64)}` }]],
    ['a non-status parent role', [{ ...refinement, refines: 'text-primary' }]],
    ['a CSS expression as a default', [{ ...refinement, defaults: { dark: 'var(--ov-error)' } }]],
    ['a non-object defaults value', [{ ...refinement, defaults: '#E28ABD' }]],
  ])('refuses %s', (_description, declarations) => {
    expect(admit(withRefinements(declarations), 'acme')).toEqual({
      ok: false,
      problems: [expect.stringMatching(/^statusRefinements(?:\[0\])? /)],
    });
  });

  it('refuses duplicate ids even if their roles differ', () => {
    const result = admit(
      withRefinements([refinement, { ...refinement, refines: 'status-attention' }]),
      'acme',
    );
    expect(result).toEqual({
      ok: false,
      problems: ['statusRefinements[1].id "status-stalled" is used twice'],
    });
  });

  it('requires the installed identity, never a name supplied by the bundle', () => {
    const exports = withRefinements([refinement]);
    expect(admit(exports)).toEqual({
      ok: false,
      problems: ['statusRefinements[0].owner cannot be verified without the installed plugin ID'],
    });
    expect(admit(exports, 'other')).toEqual({
      ok: false,
      problems: ['statusRefinements[0].owner must match the installed plugin ID "other"'],
    });
  });
});

describe('openable', () => {
  it('keeps a leaf that opens the host’s list of a type, and drops one that names no type or the host’s page of an object', () => {
    const leaf = (id: string, page: string, params?: Readonly<Record<string, string>>) => ({
      id,
      label: id,
      icon: 'box' as const,
      page,
      ...(params === undefined ? {} : { params }),
    });
    const nodes = [
      leaf('gears', 'omniview.schema', { type: 'gears' }),
      leaf('untyped', 'omniview.schema'),
      leaf('object', 'omniview.schema-object', { type: 'gears' }),
    ];

    expect(openable(nodes, {}).map(({ id }) => id)).toEqual(['gears']);
  });

  it('admits a static sidebar leaf that opens the host’s list of a type, and refuses one that names no type or the host’s page of an object', () => {
    const problemsOf = (page: string, params?: Readonly<Record<string, string>>) => {
      const base = contribution();
      const sidebar = base.sidebar as { readonly nodes: readonly unknown[] };
      const leaf = {
        id: 'gears',
        label: 'Gears',
        icon: 'box',
        page,
        ...(params === undefined ? {} : { params }),
      };
      const result = admit({
        [CONTRIBUTION_EXPORT_V1]: {
          ...base,
          sidebar: { ...sidebar, nodes: [...sidebar.nodes, leaf] },
        },
      });
      return result.ok ? [] : result.problems;
    };

    expect(problemsOf('omniview.schema', { type: 'gears' })).toEqual([]);
    expect(problemsOf('omniview.schema')).toEqual([
      'the sidebar entry "gears" opens the list of no type',
    ]);
    expect(problemsOf('omniview.schema-object', { type: 'gears' })).toEqual([
      'the sidebar entry "gears" opens no page "omniview.schema-object"',
    ]);
  });
  const nodes: readonly SidebarNodeV1[] = [
    {
      id: 'group',
      label: 'Group',
      icon: 'layers',
      children: [
        { id: 'widgets', label: 'Widgets', icon: 'box' },
        { id: 'ghost', label: 'Ghost', icon: 'box' },
      ],
    },
    {
      id: 'empty',
      label: 'Empty',
      icon: 'layers',
      children: [{ id: 'ghost2', label: 'Ghost', icon: 'box' }],
    },
    { id: 'gadgets', label: 'Gadgets', icon: 'box' },
  ];

  it('keeps the entries that open a page, the groups that still hold one, and drops the rest', () => {
    expect(openable(nodes, { widgets: {}, gadgets: {} })).toEqual([
      {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        children: [{ id: 'widgets', label: 'Widgets', icon: 'box' }],
      },
      { id: 'gadgets', label: 'Gadgets', icon: 'box' },
    ]);
  });

  it("keeps the keywords of the entries it keeps, in the entries of a group too: they are the page's names, whatever else changed", () => {
    const named: readonly SidebarNodeV1[] = [
      {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        children: [
          { id: 'widgets', label: 'Widgets', icon: 'box', keywords: ['wg'] },
          { id: 'ghost', label: 'Ghost', icon: 'box', keywords: ['gh'] },
        ],
      },
      { id: 'gadgets', label: 'Gadgets', icon: 'box', keywords: ['gd', 'gizmo'] },
    ];
    expect(openable(named, { widgets: {}, gadgets: {} })).toEqual([
      {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        children: [{ id: 'widgets', label: 'Widgets', icon: 'box', keywords: ['wg'] }],
      },
      { id: 'gadgets', label: 'Gadgets', icon: 'box', keywords: ['gd', 'gizmo'] },
    ]);
  });

  it('keeps the entries that open a page with parameters, under an id of their own, and those that open a connection; leaves out one that opens nothing, a detail page, or two things at once; and takes a badge and a colour the shell cannot draw off the row', () => {
    const named: readonly SidebarNodeV1[] = [
      {
        id: 'recent',
        label: 'Recent',
        icon: 'box',
        page: 'widgets',
        params: { filter: 'recent', sort: '' },
      },
      { id: 'lost', label: 'Lost', icon: 'box', page: 'ghost' },
      { id: 'one', label: 'One', icon: 'box', page: 'widget' },
      {
        id: 'both',
        label: 'Both',
        icon: 'box',
        connection: 'north-1',
        params: { filter: 'recent' },
      },
      {
        id: 'north',
        label: 'north',
        icon: 'server',
        connection: 'north-1',
        tone: 'magenta' as unknown as SidebarNodeV1['tone'],
        status: { role: 'attention', label: 'Needs sign-in' },
      },
    ];

    expect(openable(named, { widgets: {}, widget: { kind: 'detail' } })).toEqual([
      { id: 'recent', label: 'Recent', icon: 'box', page: 'widgets', params: { filter: 'recent' } },
      {
        id: 'north',
        label: 'north',
        icon: 'server',
        connection: 'north-1',
        status: { role: 'attention', label: 'Needs sign-in' },
      },
    ]);
  });
});

describe('the identity of the connection a node is', () => {
  const node = {
    id: 'north',
    label: 'north',
    icon: 'server',
    connection: 'north-1',
    connected: true,
  } as const;
  const identity = { visual: 'conn:acme/north-1', name: 'north' };

  it('reaches the shell as plain data, and the node is the same object while it says the same', () => {
    const given: SidebarNodeV1 = { ...node, identity };
    const [first] = openable([given], {});
    expect(first).toEqual(given);
    expect(readNodes([given])?.nodes[0]).toBe(readNodes([given])?.nodes[0]);
  });

  it('is taken off a node when it is not valid, and costs the node nothing else', () => {
    const wrong = { visual: {}, name: 'north' } as unknown as SidebarNodeV1['identity'];
    expect(openable([{ ...node, identity: wrong }], {})).toEqual([node]);
  });
});

describe('a node that is not what the contract says', () => {
  const pages = { widgets: {} };
  const good: SidebarNodeV1 = { id: 'good', label: 'Good', icon: 'box', page: 'widgets' };
  const read = (...nodes: readonly unknown[]) => {
    const given = nodes as readonly SidebarNodeV1[];
    return {
      ids: openable(given, pages).map(({ id }) => id),
      problems: liveProblems(given, pages),
    };
  };

  it.each([
    ['label', { label: { text: 'Bad' } }],
    ['label', { label: 4 }],
    ['label', { label: undefined }],
    ['id', { id: {} }],
    ['icon', { icon: {} }],
    ['children', { children: 'none' }],
    ['page', { page: {} }],
    ['params', { params: { at: {} } }],
    ['connection', { connection: 4 }],
  ])('is left out and said once when its %s is wrong', (member, wrong) => {
    const { ids, problems } = read({ ...good, id: 'bad', ...wrong }, good, {
      id: 'group',
      label: 'Group',
      icon: 'layers',
      children: [
        { ...good, id: 'bad', ...wrong },
        { ...good, id: 'inner' },
      ],
    });
    expect(ids).toEqual(['good', 'group']);
    expect(problems.length).toBeGreaterThan(0);
    expect(problems.every((problem) => problem.includes(member))).toBe(true);
  });

  it('stays when only its keywords are wrong, which the palette judges', () => {
    expect(
      openable(
        [
          { ...good, keywords: ['gd', {} as string] },
          { ...good, id: 'words', keywords: 'gd' as unknown as readonly string[] },
        ],
        pages,
      ),
    ).toEqual([
      { ...good, keywords: ['gd', null] },
      { ...good, id: 'words', keywords: null },
    ]);
  });

  it('is left out when it is no object, or throws when it is read', () => {
    const throwing = {
      ...good,
      get label(): string {
        throw new Error('no label');
      },
    };
    expect(read(null, 'node', [good], throwing, good)).toEqual({
      ids: ['good'],
      problems: expect.arrayContaining([
        'a sidebar entry is not an object',
        'a sidebar entry could not be read',
      ]) as unknown,
    });
    expect(openable('nodes' as unknown as readonly SidebarNodeV1[], pages)).toEqual([]);
  });

  it('is read once: what it says later changes nothing', () => {
    let asked = 0;
    const [node] = openable(
      [
        {
          ...good,
          get label() {
            asked += 1;
            return asked === 1 ? 'Good' : ({} as string);
          },
        },
      ],
      pages,
    );
    expect([node?.label, node?.label]).toEqual(['Good', 'Good']);
  });

  it('that holds itself, or many times more than a tree can have, ends', () => {
    const cycle: Record<string, unknown> = { id: 'cycle', label: 'Cycle', icon: 'layers' };
    cycle.children = [cycle, good];
    expect(
      openable([cycle, good] as unknown as readonly SidebarNodeV1[], pages).map(({ id }) => id),
    ).toEqual(['cycle', 'good']);
    let many: unknown = good;
    for (let level = 0; level < 28; level += 1) {
      many = {
        id: `level ${String(level)}`,
        label: 'Level',
        icon: 'layers',
        children: [many, many, many],
      };
    }

    const { ids, problems } = read(many, { ...good, id: 'last' });
    expect(ids).toContain('last');
    expect(problems).toContainEqual(expect.stringContaining('more than'));
  });

  it('is read again when the plugin changed it in place, whichever member, and is then another object', () => {
    const inner: Record<string, unknown> = {
      ...good,
      id: 'inner',
      params: { a: 'b' },
      status: { role: 'error', label: 'Bad' },
      count: { value: 1, approximate: true },
      keywords: ['one'],
    };
    const group = { id: 'group', label: 'Group', icon: 'layers', children: [inner] };
    const now = () => openable([group] as unknown as readonly SidebarNodeV1[], pages);
    let before = now();
    const change = (edit: () => void) => {
      edit();
      const after = now();
      expect(after[0]?.children?.[0]).not.toBe(before[0]?.children?.[0]);
      before = after;
      return after[0]?.children?.[0];
    };
    expect(
      change(() => {
        inner.label = 'Renamed';
      }),
    ).toMatchObject({ label: 'Renamed' });
    expect(
      change(() => {
        (inner.params as Record<string, string>).a = 'c';
      }),
    ).toMatchObject({ params: { a: 'c' } });
    expect(
      change(() => {
        (inner.status as Record<string, string>).label = 'Worse';
      }),
    ).toMatchObject({ status: { label: 'Worse' } });
    expect(
      change(() => {
        (inner.count as Record<string, unknown>).value = 2;
      }),
    ).toMatchObject({ count: { value: 2 } });
    expect(
      change(() => {
        (inner.keywords as string[])[0] = 'two';
      }),
    ).toMatchObject({ keywords: ['two'] });
    expect(
      change(() => {
        inner.expanded = true;
      }),
    ).toMatchObject({ expanded: true });
    expect(
      change(() => {
        delete inner.status;
      }),
    ).not.toHaveProperty('status');
    group.children.push({ ...good, id: 'pushed' });
    expect(now()[0]?.children?.map(({ id }) => id)).toEqual(['inner', 'pushed']);
    inner.label = {};
    expect(now()[0]?.children?.map(({ id }) => id)).toEqual(['pushed']);
    inner.label = 'Well again';
    expect(now()[0]?.children?.map(({ id }) => id)).toEqual(['inner', 'pushed']);
  });

  it('keeps the object it is, answer after answer, so that a row is drawn again only when its node is another', () => {
    expect(openable([good], pages)[0]).toBe(openable([good], pages)[0]);
  });
});

describe('readPanes', () => {
  const pane = (id: string, more: Loose = {}): Loose => ({
    id,
    title: 'Shelf',
    icon: 'layers',
    useTree: () => ({ state: 'loading' }),
    ...more,
  });

  it('does not know yet, or has the panes that are well formed, each id once and none of the static ones', () => {
    expect(readPanes(undefined, [])).toBeUndefined();
    const good = pane('Shelf 2/ü');
    expect(
      readPanes(
        [
          good,
          pane('orders'),
          pane('Shelf 2/ü'),
          pane('main'),
          pane('x', { icon: 'no-such-glyph' }),
          4,
        ],
        ['orders'],
      ),
    ).toEqual({
      panes: [good],
      problems: [
        'usePanes()[1].id "orders" is used twice',
        'usePanes()[2].id "Shelf 2/ü" is used twice',
        'usePanes()[3].id "main" is the main tree\'s',
        'usePanes()[4].icon is not a glyph name',
        'usePanes()[5] is not an object',
      ],
    });
    expect(readPanes('no', [])).toEqual({
      panes: [],
      problems: ['usePanes answered what is no list'],
    });
  });

  it('refuses an id with a control character or half a character: the window parts its own keys with them, and keeps no broken text', () => {
    const { panes, problems } = readPanes(
      ['a\u0000b', 'a\nb', '\u007f', 'a\ud800', 'a/b c'].map((id) => pane(id)),
      [],
    )!;
    expect(panes.map(({ id }) => id)).toEqual(['a/b c']);
    expect(problems).toHaveLength(4);
  });

  it("leaves out a pane that throws, holds itself or carries what is no pane's, and keeps the others", () => {
    const cycle: Record<string, unknown> = { id: 'c', label: 'C', icon: 'box' };
    cycle.children = [cycle];
    const throwing = {
      ...pane('throws'),
      get title() {
        throw new Error('no title');
      },
    };
    const { panes, problems } = readPanes(
      [pane('one'), throwing, pane('cycle', { nodes: [cycle] }), pane('more', { own: cycle })],
      [],
    )!;
    expect(panes.map(({ id }) => id)).toEqual(['one', 'more']);
    expect(() => JSON.stringify(panes)).not.toThrow();
    expect(problems.length).toBeGreaterThanOrEqual(2);
  });

  it('reads so many panes and says that there are more', () => {
    const { panes, problems } = readPanes(
      Array.from({ length: 5000 }, (_, at) => pane(String(at))),
      [],
    )!;
    expect(panes).toHaveLength(256);
    expect(problems).toEqual(['usePanes answered 5000 panes: the first 256 are read']);
  });
});

describe('readTree', () => {
  const pages = { widgets: {}, home: { kind: 'custom', scope: 'plugin' } };
  const leaf = (id: string, page = 'widgets'): SidebarNodeV1 => ({
    id,
    label: id,
    icon: 'box',
    page,
  });
  const group = (id: string, ...children: readonly SidebarNodeV1[]): SidebarNodeV1 => ({
    id,
    label: id,
    icon: 'layers',
    children,
  });
  const limits = { nodes: 1000, levels: 8 };
  const ready = (nodes: readonly SidebarNodeV1[], more: Loose = {}, within = limits) =>
    readTree({ state: 'ready', nodes, ...more }, pages, true, within);

  it('hands on that a tree loads and why there is none, and takes an answer of any other shape for a failed one', () => {
    expect(readTree({ state: 'loading' }, pages, true, limits)).toEqual({
      state: 'loading',
      problems: [],
    });
    for (const reason of ['no-access', 'not-lent', 'not-running', 'failed']) {
      expect(readTree({ state: 'unavailable', reason }, pages, true, limits)).toEqual({
        state: 'unavailable',
        reason,
        problems: [],
      });
    }

    for (const answer of [
      undefined,
      null,
      [leaf('a')],
      { state: 'ready' },
      { state: 'unavailable', reason: 'bored' },
    ]) {
      expect(readTree(answer, pages, true, limits)).toEqual({
        state: 'unavailable',
        reason: 'failed',
        problems: [expect.stringContaining('the tree is not')],
      });
    }
  });

  it('keeps what opens something, each id once, and the commands that can be drawn, and says the rest', () => {
    const read = ready([leaf('a'), leaf('lost', 'nowhere'), group('g', leaf('a'))], {
      actions: [{ id: 'new', label: 'New', icon: 'plus', page: 'widgets' }, { id: 'bad' }],
    });
    expect(read).toMatchObject({
      state: 'ready',
      nodes: [leaf('a')],
      actions: [{ id: 'new' }],
      left: 0,
    });
    expect(read.problems).toEqual([
      'the sidebar entry "lost" opens no page "nowhere"',
      'the id "a" is twice in the tree: the later entry is left out',
      'the header action "bad" needs an id, a label and a glyph of the kit, and a disabledReason that is text',
    ]);
  });

  it('draws as many nodes and levels as it is told, from the top, and counts what it leaves out', () => {
    expect(
      ready([leaf('a'), group('g', leaf('b'), leaf('c')), leaf('d')], {}, { nodes: 3, levels: 8 }),
    ).toMatchObject({ nodes: [leaf('a'), group('g', leaf('b'))], left: 2 });
    const deep = ready(
      [group('one', group('two', leaf('three')), leaf('x'))],
      {},
      { nodes: 9, levels: 2 },
    );
    expect(deep).toMatchObject({
      nodes: [group('one', leaf('x'))],
      left: 1,
      problems: ['the tree is larger than 9 nodes or 2 levels: the rest is left out'],
    });
  });

  it('of a skeleton, only what needs no connection stands where there is none', () => {
    expect(
      unconnected(
        [leaf('a'), group('g', leaf('b'), leaf('h', 'home')), group('e', leaf('c'))],
        pages,
      ),
    ).toEqual([group('g', leaf('h', 'home'))]);
  });
});

describe('a live entry that opens the page of one object', () => {
  const definition = { kind: 'Widget', identity: { name: 'name', facets: ['bay', 'shelf'] } };
  const pages = {
    widgets: {},
    detail: { kind: 'detail', definition },
    custom: { kind: 'custom', scope: 'connection', definition },
    unnamed: { kind: 'detail' },
  };
  const leaf = (page: string, params?: Readonly<Record<string, string>>): SidebarNodeV1 => ({
    id: 'late',
    label: 'Late',
    icon: 'box',
    page,
    ...(params === undefined ? {} : { params }),
  });
  const whole = { name: 'w-1', bay: 'b', shelf: 's' };

  it.each(['detail', 'custom'])(
    'is kept when its parameters name the object of a %s page, whatever else they hold',
    (page) => {
      expect(openable([leaf(page, whole)], pages)).toEqual([leaf(page, whole)]);
      expect(openable([leaf(page, { ...whole, tab: 'logs' })], pages)).toHaveLength(1);
      expect(liveProblems([leaf(page, whole)], pages)).toEqual([]);
    },
  );

  it.each([
    ['detail', 'a detail page'],
    ['custom', 'a custom page of one object'],
  ])(
    'is refused, and said why, when its parameters do not name the whole object of a %s page',
    (page, word) => {
      const cases: ReadonlyArray<readonly [Readonly<Record<string, string>> | undefined, string]> =
        [
          [undefined, '"name", "bay", "shelf"'],
          [{ bay: 'b', shelf: 's' }, '"name"'],
          [{ name: 'w-1', bay: 'b' }, '"shelf"'],
          [{ ...whole, bay: '' }, '"bay"'],
        ];
      for (const [params, missing] of cases) {
        expect(openable([leaf(page, params)], pages)).toEqual([]);
        expect(liveProblems([leaf(page, params)], pages)).toEqual([
          `the sidebar entry "late" opens ${word}, which needs an object: its params have no ${missing}`,
        ]);
      }
    },
  );

  it('takes its group with it when it was the only entry, and says so for each entry that is left out', () => {
    const nodes: readonly SidebarNodeV1[] = [
      {
        id: 'attention',
        label: 'Attention',
        icon: 'layers',
        children: [leaf('detail', { name: 'w-1' }), { ...leaf('nowhere'), id: 'lost' }],
      },
      { id: 'widgets', label: 'Widgets', icon: 'box' },
    ];
    expect(openable(nodes, pages).map(({ id }) => id)).toEqual(['widgets']);
    expect(liveProblems(nodes, pages)).toEqual([
      'the sidebar entry "late" opens a detail page, which needs an object: its params have no "bay", "shelf"',
      'the sidebar entry "lost" opens no page "nowhere"',
    ]);
    expect(
      openable(
        [
          {
            id: 'attention',
            label: 'Attention',
            icon: 'layers',
            children: [leaf('detail', whole)],
          },
        ],
        pages,
      ),
    ).toHaveLength(1);
  });

  it('names the connection of its page, and must where its tree is read in none', () => {
    const there = { ...leaf('detail', whole), connection: 'north' };
    expect(openable([there], pages)).toEqual([there]);
    expect(openable([there], pages, false)).toEqual([there]);
    expect(openable([leaf('detail', whole)], pages, false)).toEqual([]);
    expect(liveProblems([leaf('detail', whole)], pages, false)).toEqual([
      'the sidebar entry "late" opens a detail page and names no connection for it: its tree is read in none',
    ]);
    // A page that is no object's is opened as it always was.
    expect(openable([leaf('widgets')], pages, false)).toHaveLength(1);
  });

  it('names no connection for a page that is read in none, and none in the static skeleton', () => {
    const lobby = { ...pages, lobby: { kind: 'custom', scope: 'plugin' } };
    expect(liveProblems([{ ...leaf('lobby'), connection: 'north' }], lobby)).toEqual([
      'the sidebar entry "late" names a connection for a page that is read in none',
    ]);
    const value = contribution({
      sidebar: sidebar({
        nodes: [
          { id: 'widgets', label: 'Widgets', icon: 'box' },
          { id: 'w', label: 'W', icon: 'box', page: 'widgets', connection: 'north' },
        ],
      }),
    });
    expect(problemsOf(value)).toEqual([
      'the sidebar entry "w" names a connection for its page, which only an entry that a hook answers does',
    ]);
  });

  it('is held to the same as a command of a header, which says what it drops', () => {
    const act = (id: string, over: Loose) => ({
      id,
      label: id,
      icon: 'plus',
      page: 'detail',
      params: whole,
      ...over,
    });
    const actions = [
      act('here', {}),
      act('there', { connection: 'north' }),
      act('part', { params: { name: 'w-1' }, connection: 'north' }),
      { id: 'glyph', label: 'G', icon: 'no-such-glyph', onSelect: () => undefined },
      act('there', { connection: 'south' }),
      4,
    ];
    expect(paneHeader({ actions, status: { role: 'broken', label: 'x' } }, pages, false)).toEqual({
      status: undefined,
      actions: [actions[1]],
      problems: [
        "the header status is not { role, label }: a role of the kit's Status and a label",
        'the header action "here" opens a detail page and names no connection for it: its tree is read in none',
        'the header action "part" opens a detail page, which needs an object: its params have no "bay", "shelf"',
        'the header action "glyph" needs an id, a label and a glyph of the kit, and a disabledReason that is text',
        'the header action "there" is there twice',
        'a header action is not an object',
      ],
    });
  });

  it('says a target that is no target, and is refused where the page names no object', () => {
    expect(
      liveProblems(
        [{ ...leaf('widgets', { filter: 'x' }), page: undefined, connection: 'north' }],
        pages,
      ),
    ).toEqual([
      'the sidebar entry "late": connection is given with params and no page: a leaf opens the plugin\'s home in a connection, or a page it names',
    ]);
    expect(openable([leaf('unnamed', whole)], pages)).toEqual([]);
  });

  it('is still refused in the static skeleton, whose objects may not exist', () => {
    const value = contribution({
      pages: { widgets: page(), widget: detailPage() },
      sidebar: sidebar({
        nodes: [
          { id: 'w', label: 'W', icon: 'box', page: 'widget', params: { name: 'a', bay: 'b' } },
          { id: 'widgets', label: 'Widgets', icon: 'box' },
        ],
      }),
    });
    expect(problemsOf(value)).toEqual([
      'the sidebar entry "w" opens a detail page, which needs an object',
    ]);
  });
});

// The detail page was added to contract version 1 as a minor addition (the rule is written at the head of `v1.ts`): what a bundle written before it said is read as before, and
// what a host that lacks it would meet is a refusal by name. These tests hold both halves.
const detailDefinition = (patch: Loose = {}): Loose => ({
  kind: 'Widget',
  tile: { icon: 'box', tone: 'blue' },
  identity: { name: 'name', facets: ['bay'] },
  list: { page: 'widgets', label: 'Widgets' },
  tabs: [{ id: 'overview', label: 'Overview' }],
  ...patch,
});

const detailPage = (patch: Loose = {}): Loose => ({
  kind: 'detail',
  resourceType: 'type:acme/widgets',
  definition: detailDefinition(),
  usePage: () => ({}),
  ...patch,
});

describe('admit: the detail page (a minor addition to version 1)', () => {
  it('admits a contribution with a detail page beside its list page', () => {
    const value = contribution({ pages: { widgets: page(), widget: detailPage() } });

    expect(admit(exportsOf(value)).ok).toBe(true);
  });

  const unnamed = (at: string) =>
    `${at}.resourceType is not the key of the type the page shows (type:<provider>/<type>, at most 1024 bytes of UTF-8): a detail page names one`;

  it.each([
    ['none', undefined],
    ['a text that is no key', 'widgets'],
    ['the key of a connection', 'conn:acme/north'],
    ['a key with no type', 'type:acme/'],
    ['a key with no provider', 'type:/widgets'],
    ['a key on two lines', 'type:acme/\nwidgets'],
    ['a key over 1024 bytes', `type:acme/${'w'.repeat(1015)}`],
    ['a number', 7],
    ['a URL', 'type:https://example.test/widgets'],
    ['a key with a space', 'type:acme/wid gets'],
    ['a key with a no-break space', 'type:acme/wid\u00a0gets'],
    ['a key with a zero-width space', 'type:acme/wid\u200bgets'],
    ['a key with a direction override', 'type:acme/wid\u202egets'],
    ['a key with a full-width letter', 'type:acme/\uff57idgets'],
    ['a key with a parent segment', 'type:acme/../widgets'],
    ['a key that ends in a dot segment', 'type:acme/widgets/.'],
    ['a key whose provider is dots', 'type:../widgets'],
    ['a key with an empty segment', 'type:acme/things//widgets'],
    ['a key with a trailing slash', 'type:acme/widgets/'],
    ['a key with a query', 'type:acme/widgets?all'],
    ['a key with a percent escape', 'type:acme/%2e%2e'],
    ['a key with a backslash', 'type:acme/things\\widgets'],
  ])(
    'refuses a detail page whose resourceType is %s, and names the page',
    (_name, resourceType) => {
      const value = contribution({
        pages: { widgets: page(), widget: detailPage({ resourceType }) },
      });

      expect(problemsOf(value)).toEqual([unnamed('pages.widget')]);
    },
  );

  // The type keys the first-party plugins use, and the shapes a native provider's types take.
  it.each([
    'type:aws/acm::v1::Certificate',
    'type:aws/autoscaling::v1::AutoScalingGroup',
    'type:aws/ec2::v1::Instance',
    'type:aws/elbv2::v1::TargetGroup',
    'type:aws/vpc::v1::VPCEndpoint',
    'type:kubernetes/core::v1::Pod',
    'type:kubernetes/k8s:/pods',
    'type:kubernetes/k8s:apps/deployments',
    'type:kubernetes/k8s:storage.k8s.io/storageclasses',
    'type:kubernetes/k8s:admissionregistration.k8s.io/validatingadmissionpolicybindings',
    'type:kubernetes/k8s:cert-manager.io/certificates',
    'type:fixture-x-owner/fixture::v1::Thing',
  ])('admits %s as the resourceType of a detail page', (resourceType) => {
    expect(
      problemsOf(
        contribution({ pages: { widgets: page(), widget: detailPage({ resourceType }) } }),
      ),
    ).toEqual([]);
  });

  it('admits a detail page whose resourceType is a type key of 1024 bytes, with a slash in its type', () => {
    for (const resourceType of ['type:acme/acme:things/widgets', `type:acme/${'w'.repeat(1014)}`]) {
      expect(
        problemsOf(
          contribution({ pages: { widgets: page(), widget: detailPage({ resourceType }) } }),
        ),
        resourceType.slice(0, 30),
      ).toEqual([]);
    }
  });

  it('does not ask a list or a filtered list for a resourceType: a list without one is mixed, or not about a type', () => {
    const filtered = page({
      kind: 'filter-list',
      definition: definition({ filters: { fields: [] } }),
    });
    const value = contribution({ pages: { widgets: page(), filtered, widget: detailPage() } });

    expect(problemsOf(value).filter((problem) => problem.includes('resourceType'))).toEqual([]);
    expect(admit(exportsOf(contribution())).ok).toBe(true);
  });

  it('says a page id that is not plain text quoted, cut and with nothing unprintable in it', () => {
    const id = `a\n\u202eb\u2028c${'x'.repeat(5000)}`;
    const [problem] = problemsOf(
      contribution({ pages: { widgets: page(), [id]: detailPage({ resourceType: undefined }) } }),
    );

    expect(problem).toBe(unnamed(`pages."a\\n\\u{202e}b\\u{2028}c${'x'.repeat(58)}…"`));
  });

  it('refuses a page id that begins "omniview." in any case: those ids are the host\'s', () => {
    for (const id of ['omniview.anything', 'omniview.schema', 'Omniview.schema', 'OMNIVIEW.x']) {
      expect(problemsOf(contribution({ pages: { widgets: page(), [id]: page() } })), id).toEqual([
        `pages.${id} is reserved: page ids that begin "omniview." are the host's`,
      ]);
    }

    for (const id of ['omniview', 'omniview-widgets', 'widgets.omniview.all']) {
      expect(problemsOf(contribution({ pages: { widgets: page(), [id]: page() } })), id).toEqual(
        [],
      );
    }
  });

  // The page ids of the first-party plugins and of the host's fixtures, one of each shape they use.
  it.each([
    'pods',
    'clusterrolebindings',
    'connection-settings',
    'custom-resource',
    'acm/certificate',
    'ecr/pullthrough-rule',
    'eks/identityproviders',
    'Widgets_2',
    'a.b',
  ])('admits %s as a page id', (id) => {
    expect(problemsOf(contribution({ pages: { widgets: page(), [id]: page() } }))).toEqual([]);
  });

  it.each([
    ['an empty id', '', '""'],
    [
      "a full-width look-alike of the host's prefix",
      '\uff4fmniview.schema',
      '"\uff4fmniview.schema"',
    ],
    [
      "a zero-width character in the host's prefix",
      'omni\u200bview.schema',
      '"omni\\u{200b}view.schema"',
    ],
    ['a space', 'my widgets', '"my widgets"'],
    ['a parent segment', 'a/../b', 'a/../b'],
    ['a trailing slash', 'widgets/', 'widgets/'],
    ['a leading dot', '.widgets', '.widgets'],
    ['a colon', 'acme:widgets', 'acme:widgets'],
    ['more than 128 characters', 'w'.repeat(129), `"${'w'.repeat(64)}…"`],
  ])('refuses a page id with %s', (_name, id, said) => {
    expect(problemsOf(contribution({ pages: { widgets: page(), [id]: page() } }))).toEqual([
      `pages.${said} is not a page id: ASCII letters and digits, in parts joined by one of ".", "_", "-" or "/", at most 128 characters`,
    ]);
  });

  it('cuts and escapes every id it says, wherever the id is', () => {
    const hostile = `x\n\u202e${'y'.repeat(5000)}`;
    const node = (patch: Loose): Loose => ({
      id: 'widgets',
      label: 'Widgets',
      icon: 'box',
      ...patch,
    });
    const values = [
      contribution({ home: hostile }),
      contribution({ landing: hostile }),
      contribution({ sidebar: sidebar({ nodes: [node({ id: hostile })] }) }),
      contribution({ sidebar: sidebar({ nodes: [node({ id: hostile }), node({ id: hostile })] }) }),
      contribution({ sidebar: sidebar({ nodes: [node({ page: hostile })] }) }),
      contribution({ pages: { widgets: page({ kind: hostile }) } }),
      contribution({
        pages: {
          widgets: page(),
          widget: detailPage({
            definition: detailDefinition({ list: { page: hostile, label: 'Widgets' } }),
          }),
        },
      }),
      contribution({
        pages: {
          widgets: page(),
          widget: detailPage({
            definition: detailDefinition({
              tabs: [
                { id: hostile, label: 'A' },
                { id: hostile, label: 'B' },
              ],
            }),
          }),
        },
      }),
      contribution({ palette: { providers: { [hostile]: {} } } }),
      contribution({ palette: { commands: { [hostile]: {} } } }),
      contribution({ panel: { tools: { [hostile]: 1 } } }),
      contribution({ panel: { sessions: { [hostile]: 1 } } }),
    ];

    values.forEach((value, index) => {
      const problems = problemsOf(value);
      expect(problems, String(index)).not.toEqual([]);
      for (const problem of problems) {
        expect(problem, String(index)).not.toMatch(/[\p{C}\p{Zl}\p{Zp}]/u);
        expect(problem.length, problem).toBeLessThan(300);
      }
    });
  });

  it('never runs a getter of a page, and refuses the page that has one', () => {
    let reads = 0;
    const getter = <T>(made: T): PropertyDescriptor => ({
      enumerable: true,
      get: () => {
        reads += 1;
        return made;
      },
    });
    const withType = Object.defineProperty(
      detailPage(),
      'resourceType',
      getter('type:acme/widgets'),
    );
    const withDefinition = Object.defineProperty(
      detailPage(),
      'definition',
      getter(detailDefinition()),
    );
    const withList = detailPage({
      definition: Object.defineProperty(
        detailDefinition(),
        'list',
        getter({ page: 'widgets', label: 'Widgets' }),
      ),
    });
    const withName = detailPage({
      definition: detailDefinition({ identity: Object.defineProperty({}, 'name', getter('name')) }),
    });
    const pages = Object.defineProperty({ widgets: page() }, 'widget', getter(detailPage()));

    for (const value of [withType, withDefinition, withList, withName]
      .map((widget) => contribution({ pages: { widgets: page(), widget } }))
      .concat(contribution({ pages }))) {
      expect(problemsOf(value)).toEqual([
        'pages.widget is not plain data: it and its definition are plain objects, with no accessor and no inherited member',
      ]);
    }

    expect(reads).toBe(0);
  });

  it('refuses a page or a definition that inherits a member', () => {
    const inherited = Object.assign(
      Object.create({ resourceType: 'type:acme/widgets' }) as Loose,
      detailPage({ resourceType: undefined }),
    );
    delete inherited.resourceType;
    const definitionOf = Object.assign(
      Object.create({ list: { page: 'widgets', label: 'Widgets' } }) as Loose,
      detailDefinition({ list: undefined }),
    );
    delete definitionOf.list;

    for (const widget of [inherited, detailPage({ definition: definitionOf })]) {
      expect(problemsOf(contribution({ pages: { widgets: page(), widget } }))).toEqual([
        'pages.widget is not plain data: it and its definition are plain objects, with no accessor and no inherited member',
      ]);
    }

    const pages = Object.assign(Object.create({ widget: detailPage() }) as Loose, {
      widgets: page(),
    });
    expect(problemsOf(contribution({ pages }))).toEqual([
      'pages.widget is inherited: a page is a member of pages itself',
    ]);
  });

  it('refuses a home, a landing or a set of pages that is an accessor, and does not run it', () => {
    let reads = 0;
    for (const member of ['pages', 'home', 'landing']) {
      const value = contribution();
      Object.defineProperty(value, member, {
        enumerable: true,
        get: () => {
          reads += 1;
          return 'widgets';
        },
      });

      expect(problemsOf(value), member).toContain(`${member} is not a plain data member`);
    }

    expect(reads).toBe(0);
  });

  it("hands the host a copy that inherits nothing of the bundle's: a member that was absent at admission stays absent", () => {
    let reads = 0;
    const later = (above: object, name: string) =>
      Object.defineProperty(above, name, {
        configurable: true,
        get: () => {
          reads += 1;
          return 'widgets';
        },
      });
    const above = {};
    const value = Object.assign(
      Object.create(above) as Loose,
      contribution({
        pages: {
          widgets: page(),
          widget: detailPage({ definition: detailDefinition({ list: undefined }) }),
        },
      }),
    );
    const admission = admit(exportsOf(value));
    if (!admission.ok) {
      throw new Error(admission.problems.join('; '));
    }

    later(above, 'landing');

    const read = admission.contribution;
    expect(read.landing).toBeUndefined();
    expect(reads).toBe(0);
    // Every member that routes are made from is the copy's own, whether the bundle had it or not.
    const widgets: object = read.pages.widgets ?? {};
    const widget: Loose = { ...read.pages.widget };
    const definitionOf: Loose = { ...(widget.definition as Loose) };
    const owned: ReadonlyArray<readonly [object, readonly string[]]> = [
      [read, ['pages', 'home', 'landing']],
      [widgets, ['kind', 'scope', 'subject', 'pageParams', 'resourceType', 'definition']],
      [widget.definition as object, ['identity', 'list']],
      [definitionOf.identity as object, ['name', 'facets']],
    ];
    for (const [held, members] of owned) {
      expect(members.filter((name) => !Object.hasOwn(held, name))).toEqual([]);
    }
  });

  it("refuses a member of the contribution that is inherited: the host's copy would not hold it", () => {
    const value = Object.assign(Object.create({ palette: {} }) as Loose, contribution());

    expect(problemsOf(value)).toEqual([
      'palette is inherited: a member of the contribution is its own',
    ]);
  });

  it('treats a page that is not enumerable as every other page: it is checked, and it is admitted', () => {
    const hidden = (widget: Loose) =>
      contribution({
        pages: Object.defineProperty({ widgets: page() }, 'widget', { value: widget }),
      });

    expect(problemsOf(hidden(detailPage({ resourceType: undefined })))).toEqual([
      unnamed('pages.widget'),
    ]);
    const admission = admit(exportsOf(hidden(detailPage())));
    expect(admission.ok && Object.keys(admission.contribution.pages)).toEqual([
      'widgets',
      'widget',
    ]);
  });

  it('hands the host its own copy of the pages: what the bundle changes after admission is not read', () => {
    const widget = detailPage();
    const pages: Loose = { widgets: page(), widget };
    const value = contribution({ pages });
    const admission = admit(exportsOf(value));
    if (!admission.ok) {
      throw new Error(admission.problems.join('; '));
    }

    widget.resourceType = 'type:acme/gadgets';
    widget.kind = 'custom';
    (widget.definition as Loose).list = { page: 'elsewhere', label: 'Elsewhere' };
    pages.added = page();
    value.home = 'widget';

    const read = admission.contribution;
    expect(read.home).toBe('widgets');
    expect(Object.keys(read.pages)).toEqual(['widgets', 'widget']);
    expect(read.pages.widget).toMatchObject({
      kind: 'detail',
      resourceType: 'type:acme/widgets',
      definition: { list: { page: 'widgets', label: 'Widgets' } },
    });
    expect(read.pages['constructor']).toBeUndefined();
  });

  it('still admits, unchanged, a contribution written before the detail page existed: list pages only, no route parameters, no member this host added', () => {
    // The shape the first version said, frozen: nothing of the detail page in it.
    const before: Loose = {
      plugin: { name: 'Acme', accent: 'blue' },
      rail: true,
      sidebar: {
        label: 'Acme navigation',
        title: 'Acme',
        nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box' }],
      },
      pages: { widgets: { kind: 'list', definition: definition(), usePage: () => ({}) } },
      home: 'widgets',
    };
    const admission = admit(exportsOf(before));

    expect(admission.ok).toBe(true);
    expect(admission.ok && admission.contribution).toEqual(before);
  });

  it('names an unsupported page kind when refusing the bundle', () => {
    expect(problemsOf(contribution({ pages: { widgets: page({ kind: 'dashboard' }) } }))).toEqual([
      expect.stringContaining('pages.widgets.kind is "dashboard"'),
    ]);
  });

  it.each([
    [
      'a detail page without a kind of object',
      detailPage({ definition: detailDefinition({ kind: '' }) }),
      'pages.widget.definition.kind is not a non-empty string',
    ],
    [
      'a detail page without a tile',
      detailPage({ definition: detailDefinition({ tile: {} }) }),
      'pages.widget.definition.tile needs an icon',
    ],
    [
      'a detail page that names no parameter for the object',
      detailPage({ definition: detailDefinition({ identity: {} }) }),
      'pages.widget.definition.identity needs a name: the route parameter that holds it',
    ],
    [
      'facets that are not parameter names',
      detailPage({
        definition: detailDefinition({ identity: { name: 'name', facets: ['bay', 4] } }),
      }),
      'pages.widget.definition.identity.facets is not a list of parameter names',
    ],
    [
      'a list that names no page',
      detailPage({ definition: detailDefinition({ list: { label: 'Widgets' } }) }),
      'pages.widget.definition.list needs a page and a label',
    ],
    [
      'a list that is not a list page of the contribution',
      detailPage({ definition: detailDefinition({ list: { page: 'gadgets', label: 'Gadgets' } }) }),
      'pages.widget.definition.list.page "gadgets" is not a list page of this contribution',
    ],
    [
      'a list that is a detail page itself',
      detailPage({ definition: detailDefinition({ list: { page: 'widget', label: 'Widget' } }) }),
      'pages.widget.definition.list.page "widget" is not a list page of this contribution',
    ],
    [
      'no tabs',
      detailPage({ definition: detailDefinition({ tabs: [] }) }),
      'pages.widget.definition.tabs is not a list with a tab in it',
    ],
    [
      'a tab without a label',
      detailPage({ definition: detailDefinition({ tabs: [{ id: 'overview' }] }) }),
      'pages.widget.definition.tabs[0] needs an id and a label',
    ],
    [
      'two tabs with one id',
      detailPage({
        definition: detailDefinition({
          tabs: [
            { id: 'a', label: 'A' },
            { id: 'a', label: 'B' },
          ],
        }),
      }),
      'pages.widget.definition.tabs[1].id "a" is used twice',
    ],
    [
      'a detail page without a data hook',
      detailPage({ usePage: undefined }),
      'pages.widget.usePage is not a function',
    ],
  ])('refuses %s', (_name, widget, expected) => {
    expect(problemsOf(contribution({ pages: { widgets: page(), widget } }))).toContain(expected);
  });

  it('accepts a detail page with no list: nothing to lead back to', () => {
    const value = contribution({
      pages: {
        widgets: page(),
        widget: detailPage({ definition: detailDefinition({ list: undefined }) }),
      },
    });

    expect(admit(exportsOf(value)).ok).toBe(true);
  });

  it('refuses a home that is a detail page, and a sidebar entry that opens one: both need an object the window does not have', () => {
    const value = contribution({
      pages: { widgets: page(), widget: detailPage() },
      home: 'widget',
      sidebar: sidebar({ nodes: [{ id: 'widget', label: 'Widget', icon: 'box' }] }),
    });

    expect(problemsOf(value)).toEqual(
      expect.arrayContaining([
        'the sidebar entry "widget" opens a detail page, which needs an object',
        'home "widget" is a detail page, which needs an object: the window could not open it',
      ]),
    );
  });

  it("does not offer a detail page as an entry the sidebar's data hook answered", () => {
    const nodes: readonly SidebarNodeV1[] = [
      { id: 'widgets', label: 'Widgets', icon: 'box' },
      { id: 'widget', label: 'Widget', icon: 'box' },
    ];

    expect(openable(nodes, { widgets: page(), widget: detailPage() })).toEqual([
      { id: 'widgets', label: 'Widgets', icon: 'box' },
    ]);
  });
});

describe('admit: the filter list', () => {
  const field = {
    kind: 'string',
    id: 'node',
    label: 'Node',
    suggest: 'observed',
    visual: { icon: 'server', tone: 'blue' },
    description: 'Filter widgets by placement.',
    read: () => {
      throw new Error('Not a row read');
    },
  };
  const filtered = (patch: Loose) =>
    page({
      kind: 'filter-list',
      definition: definition({ filters: { fields: [field], primary: 'node' }, ...patch }),
    });

  it('admits the filter list as home and as the list of its detail page without calling its field reader', () => {
    const value = contribution({ pages: { widgets: filtered({}), widget: detailPage() } });
    const admission = admit(exportsOf(value));
    expect(admission.ok && admission.contribution).toEqual(value);
    expect(
      openable([{ id: 'widgets', label: 'Widgets', icon: 'box' }], value.pages as Loose),
    ).toHaveLength(1);
  });

  it.each([
    { filters: undefined },
    { filters: { fields: [field, field] } },
    { filters: { fields: [{ ...field, read: 'node' }] } },
    {
      filters: {
        fields: [
          {
            kind: 'choice',
            id: 'site',
            label: 'Site',
            read: field.read,
            options: [{ value: 'east', label: 'East', visual: { role: 'running', queued: true } }],
          },
        ],
      },
    },
    // The host draws a plugin's mark, by the rail's own rule: an image named in a filter would be drawn as a plugin's mark, the plugin's own or another's.
    {
      filters: {
        fields: [{ ...field, visual: { icon: 'server', image: '/_/plugins/acme/icon?v=1' } }],
        primary: 'node',
      },
    },
    {
      filters: {
        fields: [
          {
            kind: 'choice',
            id: 'site',
            label: 'Site',
            read: field.read,
            options: [
              {
                value: 'east',
                label: 'East',
                visual: { icon: 'server', image: '/_/plugins/other/icon?v=1' },
              },
            ],
          },
        ],
      },
    },
  ])('refuses the whole bundle if a filter list has an invalid catalog', (patch) => {
    const value = contribution({ pages: { widgets: page(), filtered: filtered(patch) } });
    expect(problemsOf(value)).toEqual([
      expect.stringContaining('pages.filtered.definition.filters'),
    ]);
  });

  it('refuses a filter list as a plugin-scoped landing', () => {
    const value = contribution({ landing: 'widgets', pages: { widgets: filtered({}) } });
    expect(problemsOf(value)).toEqual(
      expect.arrayContaining([expect.stringContaining('landing "widgets" is a filter-list page')]),
    );
  });
});

// The overview page was added to contract version 1 as a minor addition (HM3; the rule is at the head of `v1.ts`): the page of a SCOPE (a connection), where the detail page is the page of an object. What a bundle written
// before it said is read as before (the tests above are unchanged), and what a host that lacks it meets is a refusal by name: that host reads `kind` as `list` or `detail` only, so a bundle that writes `overview` is refused at
// admission, in the words its own check had: `pages.<id>.kind is "overview", and this version draws "list" and "detail" pages`, which is what the first test below prints when it runs against that host's admission.
const overviewDefinition = (patch: Loose = {}): Loose => ({
  title: 'Overview',
  tile: { icon: 'server', tone: 'blue' },
  tabs: [{ id: 'overview', label: 'Overview' }],
  ...patch,
});

const overviewPage = (patch: Loose = {}): Loose => ({
  kind: 'overview',
  definition: overviewDefinition(),
  usePage: () => ({}),
  ...patch,
});

describe('admit: the overview page (a minor addition to version 1)', () => {
  it('admits a contribution with an overview page beside its list page, and hands back what it says', () => {
    const value = contribution({ pages: { widgets: page(), overview: overviewPage() } });
    // The problems first: a host that does not know the page says, by name, what it does not draw.
    expect(problemsOf(value)).toEqual([]);

    const admission = admit(exportsOf(value));
    expect(admission.ok && admission.contribution).toEqual(value);
  });

  it('admits an overview page as the home of the plugin and as an entry of its sidebar: it needs no object, so the window can open it', () => {
    const value = contribution({
      pages: { overview: overviewPage(), widgets: page() },
      home: 'overview',
      sidebar: sidebar({
        nodes: [
          { id: 'overview', label: 'Overview', icon: 'server' },
          {
            id: 'group',
            label: 'Group',
            icon: 'layers',
            children: [{ id: 'widgets', label: 'Widgets', icon: 'box' }],
          },
        ],
      }),
    });

    expect(problemsOf(value)).toEqual([]);
  });

  it('admits an overview page that has only a title, a tile and tabs: no identity and no list, which is what makes it the page of a scope', () => {
    const value = contribution({
      pages: {
        widgets: page(),
        overview: overviewPage({
          definition: {
            title: 'Overview',
            tile: { icon: 'server' },
            tabs: [
              { id: 'overview', label: 'Overview' },
              { id: 'more', label: 'More', icon: 'box' },
            ],
          },
        }),
      },
    });

    expect(problemsOf(value)).toEqual([]);
  });

  it.each([
    [
      'an overview page without a title',
      overviewPage({ definition: overviewDefinition({ title: ' ' }) }),
      'pages.overview.definition.title is not a non-empty string',
    ],
    [
      'an overview page without a tile',
      overviewPage({ definition: overviewDefinition({ tile: {} }) }),
      'pages.overview.definition.tile needs an icon',
    ],
    [
      'an overview page whose tile is not an object',
      overviewPage({ definition: overviewDefinition({ tile: 'server' }) }),
      'pages.overview.definition.tile needs an icon',
    ],
    [
      'no tabs',
      overviewPage({ definition: overviewDefinition({ tabs: [] }) }),
      'pages.overview.definition.tabs is not a list with a tab in it',
    ],
    [
      'tabs that are not a list',
      overviewPage({ definition: overviewDefinition({ tabs: 'overview' }) }),
      'pages.overview.definition.tabs is not a list with a tab in it',
    ],
    [
      'a tab without a label',
      overviewPage({ definition: overviewDefinition({ tabs: [{ id: 'overview' }] }) }),
      'pages.overview.definition.tabs[0] needs an id and a label',
    ],
    [
      'two tabs with one id',
      overviewPage({
        definition: overviewDefinition({
          tabs: [
            { id: 'a', label: 'A' },
            { id: 'a', label: 'B' },
          ],
        }),
      }),
      'pages.overview.definition.tabs[1].id "a" is used twice',
    ],
    [
      'an overview page without a data hook',
      overviewPage({ usePage: undefined }),
      'pages.overview.usePage is not a function',
    ],
    [
      'an overview page whose definition is not an object',
      overviewPage({ definition: 'Overview' }),
      'pages.overview.definition is not an object',
    ],
  ])('refuses %s, in the words of its own member', (_name, overview, expected) => {
    expect(problemsOf(contribution({ pages: { widgets: page(), overview } }))).toContain(expected);
  });

  it("refuses a definition one member at a time: each problem is that member's alone, and no other is added", () => {
    expect(
      problemsOf(
        contribution({
          pages: {
            widgets: page(),
            overview: overviewPage({ definition: overviewDefinition({ title: '' }) }),
          },
        }),
      ),
    ).toEqual(['pages.overview.definition.title is not a non-empty string']);
    expect(
      problemsOf(
        contribution({
          pages: {
            widgets: page(),
            overview: overviewPage({ definition: overviewDefinition({ tile: {} }) }),
          },
        }),
      ),
    ).toEqual(['pages.overview.definition.tile needs an icon']);
    expect(
      problemsOf(
        contribution({
          pages: {
            widgets: page(),
            overview: overviewPage({ definition: overviewDefinition({ tabs: [] }) }),
          },
        }),
      ),
    ).toEqual(['pages.overview.definition.tabs is not a list with a tab in it']);
  });

  it('still refuses a detail page as an entry of the sidebar and as home beside an overview page that is both: only the detail page needs an object', () => {
    const widget = detailPage({ definition: detailDefinition({ list: undefined }) });
    const value = contribution({
      pages: { overview: overviewPage(), widget },
      home: 'overview',
      sidebar: sidebar({
        nodes: [
          { id: 'overview', label: 'Overview', icon: 'server' },
          { id: 'widget', label: 'Widget', icon: 'box' },
        ],
      }),
    });

    expect(problemsOf(value)).toEqual([
      'the sidebar entry "widget" opens a detail page, which needs an object',
    ]);
    expect(problemsOf({ ...value, home: 'widget' })).toContain(
      'home "widget" is a detail page, which needs an object: the window could not open it',
    );
  });

  it("offers an overview page as an entry the sidebar's data hook answered, where a detail page is not offered: it opens with no object", () => {
    const nodes: readonly SidebarNodeV1[] = [
      { id: 'overview', label: 'Overview', icon: 'server' },
      { id: 'widget', label: 'Widget', icon: 'box' },
      {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        children: [
          { id: 'overview', label: 'Overview again', icon: 'server' },
          { id: 'ghost', label: 'Ghost', icon: 'box' },
        ],
      },
    ];

    expect(openable(nodes, { overview: overviewPage(), widget: detailPage() })).toEqual([
      { id: 'overview', label: 'Overview', icon: 'server' },
      {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        children: [{ id: 'overview', label: 'Overview again', icon: 'server' }],
      },
    ]);
  });

  it("reads the tabs of an overview page as it reads those of a detail page: one check, the same words with the page's own place", () => {
    const bad = { tabs: [{ id: 'a', label: 'A' }, { id: 'a', label: 'B' }, { id: 'c' }] };
    const overview = problemsOf(
      contribution({
        pages: { widgets: page(), overview: overviewPage({ definition: overviewDefinition(bad) }) },
      }),
    );
    const detail = problemsOf(
      contribution({
        pages: { widgets: page(), widget: detailPage({ definition: detailDefinition(bad) }) },
      }),
    );

    expect(overview.map((problem) => problem.replace('pages.overview.', 'pages.page.'))).toEqual(
      detail.map((problem) => problem.replace('pages.widget.', 'pages.page.')),
    );
    expect(overview).toHaveLength(2);
  });

  it.each<[string, unknown]>([
    ['a text', 'tabs'],
    ['a list with a member that is not a point ID', ['tabs', 'not a point']],
    ['a list with a number', [3]],
  ])(
    'refuses tab points that are %s, and admits a page that states none or states points',
    (_name, tabPoints) => {
      expect(
        problemsOf(
          contribution({
            pages: {
              widgets: page(),
              widget: detailPage({ definition: detailDefinition({ tabPoints }) }),
            },
          }),
        ),
      ).toContain('pages.widget.definition.tabPoints is not a list of point IDs');
      expect(
        problemsOf(
          contribution({
            pages: {
              widgets: page(),
              widget: detailPage({
                definition: detailDefinition({ tabPoints: ['tabs', 'panels'] }),
              }),
            },
          }),
        ),
      ).toEqual([]);
      expect(
        problemsOf(
          contribution({
            pages: {
              widgets: page(),
              widget: detailPage({ definition: detailDefinition({ tabPoints: [] }) }),
            },
          }),
        ),
      ).toEqual([]);
    },
  );

  it('is the same in types: an overview page is a page of the contribution, with the definition and the hook the contract names', () => {
    const overview: PageV1 = {
      kind: 'overview',
      definition: {
        title: 'Overview',
        tile: { icon: 'server' },
        tabs: [{ id: 'overview', label: 'Overview' }],
      },
      usePage: () => ({
        source: {
          state: { kind: 'loading' },
          view: undefined,
          refreshing: false,
          refresh: async () => undefined,
        },
      }),
    };
    const pages: ContributionV1['pages'] = { overview };

    expect(pages.overview?.kind).toBe('overview');
  });
});

// The prefetch hook is a minor addition to version 1 (P1; the rule is at the head of `v1.ts`): every kind of page may carry an optional `usePrefetch`, the read-only warm-up of what `usePage` reads, which the host mounts while a person shows intent. A bundle written before it has none and is admitted and drawn as before.
describe('admit: usePrefetch (a minor addition to version 1)', () => {
  const field = {
    kind: 'string',
    id: 'node',
    label: 'Node',
    suggest: 'observed',
    visual: { icon: 'server', tone: 'blue' },
    description: 'Filter widgets by placement.',
    read: () => undefined,
  };
  const kinds: ReadonlyArray<readonly [string, (patch: Loose) => Loose]> = [
    ['a list page', (patch) => page(patch)],
    [
      'a filter list page',
      (patch) =>
        page({
          kind: 'filter-list',
          definition: definition({ filters: { fields: [field], primary: 'node' } }),
          ...patch,
        }),
    ],
    ['a detail page', (patch) => detailPage(patch)],
    ['an overview page', (patch) => overviewPage(patch)],
    ['a custom page', (patch) => customPage(patch)],
  ];
  const pagesOf = (widgets: Loose): Loose => ({
    widgets: page(),
    widget: detailPage(),
    overview: overviewPage(),
    landing: customPage(),
    extra: widgets,
  });

  it.each(kinds)('admits %s with a prefetch hook, and with none', (_name, make) => {
    expect(
      problemsOf(contribution({ pages: pagesOf(make({ usePrefetch: () => undefined })) })),
    ).toEqual([]);
    expect(problemsOf(contribution({ pages: pagesOf(make({ usePrefetch: undefined })) }))).toEqual(
      [],
    );
  });

  it.each(kinds)('refuses %s whose prefetch hook is not a function, by name', (_name, make) => {
    expect(problemsOf(contribution({ pages: pagesOf(make({ usePrefetch: 'warm' })) }))).toContain(
      'pages.extra.usePrefetch is not a function',
    );
  });

  it("hands back the plugin's own hook untouched", () => {
    const usePrefetch = (): undefined => undefined;
    const result = admit(exportsOf(contribution({ pages: { widgets: page({ usePrefetch }) } })));

    expect(result.ok && result.contribution.pages.widgets?.usePrefetch).toBe(usePrefetch);
  });
});

// The custom page and the landing were added to contract version 1 as a minor addition (KL2; the rule is at the head of `v1.ts`): a page the plugin draws itself, read in a connection or in none, and the page a plugin opens at when no connection is named. What a bundle written
// before them said is read as before (the tests above are unchanged but for the two words that list the kinds), and what a host that lacks them meets is a refusal by name, which the words of the test below that names the kind are.
const Body = (): null => null;
const customPage = (patch: Loose = {}): Loose => ({
  kind: 'custom',
  scope: 'plugin',
  title: 'Landing',
  icon: 'house',
  Body,
  ...patch,
});

describe('admit: the custom page and the landing (a minor addition to version 1)', () => {
  it('admits a contribution with a custom page of each scope and a landing, and hands back what it says: the problems first, since a host that lacks the kind says them', () => {
    const value = contribution({
      pages: {
        widgets: page(),
        landing: customPage(),
        about: customPage({ title: 'Connection settings', subject: 'id' }),
        several: customPage({ title: 'Gateways', layout: 'pane', pageParams: ['kind'] }),
        settings: customPage({ scope: 'connection', title: 'Settings', layout: 'pane' }),
      },
      landing: 'landing',
    });
    expect(problemsOf(value)).toEqual([]);

    const admission = admit(exportsOf(value));
    expect(admission.ok && admission.contribution).toEqual(value);
  });

  it("admits a Body that is a component of React's own making, not a plain function: a memoised one is an object that draws", () => {
    const memoised = { $$typeof: Symbol.for('react.memo'), type: Body };

    expect(
      problemsOf(
        contribution({ pages: { widgets: page(), landing: customPage({ Body: memoised }) } }),
      ),
    ).toEqual([]);
  });

  it('still admits, unchanged, a bundle written before the custom page and the landing existed: no custom page, no landing, no member this host added', () => {
    const before: Loose = {
      plugin: { name: 'Acme', accent: 'blue' },
      rail: true,
      sidebar: {
        label: 'Acme navigation',
        title: 'Acme',
        nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box' }],
      },
      pages: { widgets: { kind: 'list', definition: definition(), usePage: () => ({}) } },
      home: 'widgets',
    };
    const admission = admit(exportsOf(before));

    expect(admission.ok && admission.contribution).toEqual(before);
  });

  // The object of a custom page is a minor addition too: what names the object of a detail page, for a page the plugin draws.
  const object = (patch: Loose = {}): Loose => ({
    kind: 'Order',
    tile: { icon: 'box' },
    identity: { name: 'name', facets: ['region'] },
    list: { page: 'orders', label: 'Orders' },
    ...patch,
  });
  const withObject = (definition: unknown, patch: Loose = {}): Loose =>
    contribution({
      pages: {
        widgets: page(),
        orders: customPage({ scope: 'connection' }),
        order: customPage({ scope: 'connection', definition, ...patch }),
      },
    });

  it("admits a custom page of one object whose list is a custom page or a list page, and keeps the object in the host's copy", () => {
    expect(problemsOf(withObject(object()))).toEqual([]);
    expect(problemsOf(withObject(object({ list: { page: 'widgets', label: 'Widgets' } })))).toEqual(
      [],
    );
    const everywhere = customPage({ scope: 'plugin' });
    expect(
      problemsOf(
        contribution({
          pages: {
            widgets: page(),
            orders: everywhere,
            order: { ...everywhere, definition: object() },
          },
        }),
      ),
    ).toEqual([]);
    const admission = admit(exportsOf(withObject(object())));
    expect(admission.ok && admission.contribution.pages.order).toMatchObject({
      definition: object(),
    });
  });

  it.each([
    [
      'an object without the parameter that names it',
      withObject(object({ identity: {} })),
      'pages.order.definition.identity needs a name',
    ],
    [
      'an object without a kind',
      withObject(object({ kind: '' })),
      'pages.order.definition.kind is not a non-empty string',
    ],
    ['an object that is no object', withObject('order'), 'pages.order.definition is not an object'],
    [
      'an object read in no connection whose list is read in one',
      withObject(object(), { scope: 'plugin' }),
      'pages.order.definition.list.page "orders" is not a list page of this contribution',
    ],
    [
      'an object read in no connection whose list is a list page',
      withObject(object({ list: { page: 'widgets', label: 'Widgets' } }), { scope: 'plugin' }),
      'pages.order.definition.list.page "widgets" is not a list page of this contribution',
    ],
    [
      'a list that is no page',
      withObject(object({ list: { page: 'nothing', label: 'x' } })),
      'pages.order.definition.list.page "nothing" is not a list page of this contribution',
    ],
    [
      'a list that is the page of an object itself',
      withObject(object({ list: { page: 'order', label: 'x' } })),
      'pages.order.definition.list.page "order" is not a list page of this contribution',
    ],
  ])('refuses %s', (_name, value, expected) => {
    expect(problemsOf(value).some((problem) => problem.startsWith(expected))).toBe(true);
  });

  it('refuses a home and a sidebar entry that open a custom page of one object: the window has no object for them', () => {
    const value = {
      ...withObject(object()),
      home: 'order',
      sidebar: {
        label: 'Acme',
        title: 'Acme',
        nodes: [{ id: 'order', label: 'Order', icon: 'box' }],
      },
    };
    expect(problemsOf(value)).toEqual(
      expect.arrayContaining([
        'the sidebar entry "order" opens a custom page of one object, which needs an object',
        'home "order" is a custom page of one object, which needs an object: the window could not open it',
      ]),
    );
  });

  /** A page that follows dimensions of a plugin that declares two. */
  const withDimensions = (dimensions: unknown, over: Loose = {}): Loose =>
    contribution({
      scopes: ['zone', 'bay'].map((dimension) => ({
        dimension,
        label: 'Zones',
        icon: 'folder-tree',
        words: { all: 'All zones', other: 'zones', search: 'Search zones', empty: 'No zones' },
      })),
      pages: { widgets: page(), notes: customPage({ scope: 'connection', dimensions, ...over }) },
    });

  it.each([[['zone']], [['bay']], [[]], [undefined]])(
    'admits a page of a connection that follows the dimensions %j of the plugin',
    (dimensions) => {
      expect(problemsOf(withDimensions(dimensions))).toEqual([]);
    },
  );

  it.each([
    [
      'a dimension of a page read in no connection',
      withDimensions(['zone'], { scope: 'plugin' }),
      'pages.notes.dimensions names the scope of a page of scope "connection"',
    ],
    [
      'dimensions that are not a list',
      withDimensions('zone'),
      'pages.notes.dimensions is not a list',
    ],
    [
      'a dimension the plugin does not declare',
      withDimensions(['shelf']),
      'pages.notes.dimensions names "shelf", which is not a dimension of scopes',
    ],
    [
      'a dimension that is no name',
      withDimensions([1]),
      'pages.notes.dimensions names "1", which is not a dimension of scopes',
    ],
    [
      'more dimensions than the lane has room for',
      withDimensions(['zone', 'bay']),
      'pages.notes.dimensions has 2 names: the scope lane has room for 1 beside the connection',
    ],
  ])('refuses %s', (_name, value, expected) => {
    expect(problemsOf(value)).toEqual([expected]);
  });

  it.each([
    [
      'a custom page of a scope this version does not have',
      customPage({ scope: 'window' }),
      'pages.landing.scope is "window", and a custom page is read in the "plugin" or in a "connection"',
    ],
    [
      'a custom page without a title',
      customPage({ title: ' ' }),
      'pages.landing.title is not a non-empty string',
    ],
    [
      'a custom page without a glyph',
      customPage({ icon: undefined }),
      'pages.landing.icon is not a glyph name',
    ],
    [
      'a custom page without a body',
      customPage({ Body: undefined }),
      'pages.landing.Body is not a component',
    ],
    [
      'a custom page whose layout is not one the shell has',
      customPage({ layout: 'grid' }),
      'pages.landing.layout is none of "document", "pane" and "frame"',
    ],
    [
      'a custom page whose subject is empty',
      customPage({ subject: '' }),
      'pages.landing.subject is not a non-empty string',
    ],
    [
      'a custom page whose subject is not the name of a parameter',
      customPage({ subject: 7 }),
      'pages.landing.subject is not a non-empty string',
    ],
  ])('refuses %s, in the words of its own member', (_name, landing, expected) => {
    expect(problemsOf(contribution({ pages: { widgets: page(), landing } }))).toEqual([expected]);
  });

  it.each([[[]], [['list', '']], ['list'], [['connection']]])(
    'refuses a custom page whose pageParams are %j: they name parameters of the route, and the connection is none',
    (pageParams) => {
      const landing = customPage({ pageParams });
      expect(problemsOf(contribution({ pages: { widgets: page(), landing } }))).toEqual([
        'pages.landing.pageParams is not a list of names of route parameters',
      ]);
    },
  );

  it.each([
    ['a page the plugin does not have', 'gadgets', 'landing "gadgets" is not one of the pages'],
    [
      'a list page',
      'widgets',
      'landing "widgets" is a list page: a landing is a custom page of scope "plugin"',
    ],
    [
      'a custom page that is read in a connection',
      'connected',
      'landing "connected" is a custom page of scope "connection": a landing is read in no connection, so its scope is "plugin"',
    ],
  ])(
    'refuses a landing that is %s, with one sentence that says what a landing is',
    (_name, landing, expected) => {
      const value = contribution({
        pages: {
          widgets: page(),
          landing: customPage(),
          connected: customPage({ scope: 'connection' }),
        },
        landing,
      });

      expect(problemsOf(value)).toEqual([expected]);
    },
  );

  it('says a landing that is an overview page or a detail page by its kind: neither is read in no connection', () => {
    const overview = problemsOf(
      contribution({ pages: { widgets: page(), overview: overviewPage() }, landing: 'overview' }),
    );
    const detail = problemsOf(
      contribution({
        pages: {
          widgets: page(),
          widget: detailPage({ definition: detailDefinition({ list: undefined }) }),
        },
        landing: 'widget',
      }),
    );

    expect(overview).toEqual([
      'landing "overview" is an overview page: a landing is a custom page of scope "plugin"',
    ]);
    expect(detail).toEqual([
      'landing "widget" is a detail page: a landing is a custom page of scope "plugin"',
    ]);
  });

  it('lets a custom page be an entry of the sidebar and the page a connection opens: the window can open it with no object', () => {
    const value = contribution({
      pages: {
        widgets: page(),
        landing: customPage(),
        settings: customPage({ scope: 'connection', title: 'Settings' }),
      },
      home: 'settings',
      landing: 'landing',
      sidebar: sidebar({
        nodes: [
          { id: 'landing', label: 'Landing', icon: 'house' },
          { id: 'settings', label: 'Settings', icon: 'settings-2' },
        ],
      }),
    });

    expect(problemsOf(value)).toEqual([]);
  });
});

// The landing's seams (KL7) are minor additions on the terms of the sidebar on a landing (the rule is at the head of `v1.ts`): `pluginScope` is a NEW optional member of the sidebar, and `expanded` of a node. A host that predates them never reads either; this one refuses a malformed `pluginScope` by name
// and keeps `expanded` on a group of what a hook answers.
describe("admit: the landing's seams (KL7, a minor addition to version 1)", () => {
  it.each([
    [{ title: 'Connections', label: 'Acme connections' }],
    [{ title: 'Connections' }],
    [{ label: 'Acme connections' }],
    [{}],
  ])(
    'admits what the sidebar is called on a page that is read in no connection, %j, and hands back what it says',
    (pluginScope) => {
      const value = contribution({ sidebar: sidebar({ pluginScope }) });
      const admission = admit(exportsOf(value));

      expect(admission.ok && admission.contribution).toEqual(value);
    },
  );

  it.each([
    [
      'a plugin-scope name that is not an object',
      'Connections',
      'sidebar.pluginScope is not an object',
    ],
    [
      'a plugin-scope title that is empty',
      { title: ' ' },
      'sidebar.pluginScope.title is not a non-empty string',
    ],
    [
      'a plugin-scope label that is not text',
      { label: 3 },
      'sidebar.pluginScope.label is not a non-empty string',
    ],
  ])('refuses %s, in the words of its own member', (_name, pluginScope, expected) => {
    expect(problemsOf(contribution({ sidebar: sidebar({ pluginScope }) }))).toEqual([expected]);
  });

  it('keeps `expanded` on a group of what a hook answers: the gate takes nothing off a group that says it starts open', () => {
    const nodes: readonly SidebarNodeV1[] = [
      {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        expanded: true,
        children: [{ id: 'widgets', label: 'Widgets', icon: 'box' }],
      },
    ];

    expect(openable(nodes, { widgets: {} })).toEqual(nodes);
  });
});

// The keywords of a sidebar node (C1e) are a minor addition to version 1, on the terms of the palette's providers (the rule is at the head of `v1.ts`): `keywords` is a NEW optional member of a node, and a host that
// predates it never reads it. Admission does not read it at all: what a plugin says there, a sidebar hook answers anew on every render, so it is read where it is used (`sidebarKeywords.ts`), and a keyword that is not
// valid is left out with a problem there, never a reason to refuse a bundle or to lose a node.
describe("admit: the sidebar's keywords (a minor addition to version 1)", () => {
  const withNodes = (nodes: unknown) =>
    contribution({ sidebar: sidebar({ nodes }), pages: { widgets: page(), gadgets: page() } });
  const widgets = (extra: Loose = {}): Loose => ({
    id: 'widgets',
    label: 'Widgets',
    icon: 'box',
    ...extra,
  });

  it("admits a node with keywords, in a group and at the top, and hands back the plugin's own object", () => {
    const value = withNodes([
      {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        children: [widgets({ keywords: ['wg', 'widget'] })],
      },
      widgets({ id: 'gadgets', keywords: [] }),
    ]);
    expect(admit(exportsOf(value))).toMatchObject({ ok: true, contribution: value });
  });

  it('is not made refuse by a keyword that is not valid, whatever its shape: the words are read where they are used, and the bad ones left out there', () => {
    for (const keywords of [
      3,
      'ns',
      null,
      [3, '', 'two words', 'x'.repeat(100)],
      Array.from({ length: 1000 }, () => 'k'),
      { 0: 'ns' },
    ]) {
      expect(problemsOf(withNodes([widgets({ keywords })])), JSON.stringify(keywords)).toEqual([]);
    }
  });

  describe('a plugin built against the older contract, and one built against this, load in either host', () => {
    it('this host admits a bundle written before the keywords, whose nodes carry none, and hands back its own object', () => {
      const value = contribution();
      expect(JSON.stringify(value.sidebar)).not.toContain('keywords');
      expect(admit(exportsOf(value))).toMatchObject({ ok: true, contribution: value });
    });

    it('a host that predates the keywords admits a bundle that has them: what it reads of a node is the same, member for member, and `keywords` is the only member it does not', () => {
      const READ_BEFORE = ['id', 'label', 'icon', 'count', 'children'];
      const newer = widgets({ count: 3, keywords: ['wg'] });
      const { keywords: _keywords, ...before } = newer;

      expect(Object.keys(newer).filter((name) => !READ_BEFORE.includes(name))).toEqual([
        'keywords',
      ]);
      expect(Object.keys(before).filter((name) => !READ_BEFORE.includes(name))).toEqual([]);
      for (const name of Object.keys(before)) {
        expect(newer[name], name).toBe(before[name]);
      }

      expect(problemsOf(withNodes([before]))).toEqual([]);
      expect(problemsOf(withNodes([newer]))).toEqual([]);
      // The verdict on everything else does not depend on the member: a node that is wrong in an older way is wrong with it and without it, in the same words.
      expect(problemsOf(withNodes([{ ...newer, icon: undefined }]))).toEqual(
        problemsOf(withNodes([{ ...before, icon: undefined }])),
      );
      expect(problemsOf(withNodes([newer, newer]))).toEqual(
        problemsOf(withNodes([before, before])),
      );
    });

    it('is the same in types, both ways: a node of the older contract is a node, and a node is a node of the older contract with a member more', () => {
      const before: ShellTreeNode = {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        children: [{ id: 'widgets', label: 'Widgets', icon: 'box', count: 3 }],
      };
      const asNew: SidebarNodeV1 = before;
      const newer: SidebarNodeV1 = {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        children: [{ id: 'widgets', label: 'Widgets', icon: 'box', count: 3, keywords: ['wg'] }],
      };
      const asOlder: ShellTreeNode = newer;

      expect(asNew.keywords).toBeUndefined();
      expect(asOlder.id).toBe('group');
      // A contribution whose sidebar is written either way is one.
      const contributionOf = (nodes: readonly SidebarNodeV1[]): ContributionV1['sidebar'] => ({
        label: 'Acme navigation',
        title: 'Acme',
        nodes,
      });
      expect(contributionOf([before]).nodes).toHaveLength(1);
      expect(contributionOf([newer]).nodes).toHaveLength(1);
    });
  });
});

// The rail entry (S2a) is the other minor addition to version 1 (the rule is at the head of `v1.ts`). Its first half: what a bundle written before it said, `rail: true` or no rail, is
// read as before. Its second half: the shape it adds is refused by name when it is wrong. A host without it refuses any bundle that writes an entry, because it reads `rail` only as
// absent or `true` (`rail is neither absent nor true`, the check this file replaced).
describe('admit: the rail entry (a minor addition to version 1)', () => {
  it('admits an entry with a glyph, a name and a place, an entry with a glyph alone, and `true`', () => {
    for (const rail of [
      { icon: 'layers', label: 'Acme tools', order: 20 },
      { icon: 'layers' },
      true,
      undefined,
    ]) {
      expect(admit(exportsOf(contribution({ rail }))).ok).toBe(true);
    }
  });

  it('admits a bundle written before the entry, with `rail: true` and with no rail, and hands back its own object', () => {
    const withTrue = contribution();
    const { rail: _rail, ...without } = contribution();

    expect(admit(exportsOf(withTrue))).toMatchObject({ ok: true, contribution: withTrue });
    expect(admit(exportsOf(without))).toMatchObject({ ok: true, contribution: without });
  });

  it.each([
    ['an entry with no glyph', { label: 'Acme' }, 'rail.icon is not a glyph name'],
    ['an entry whose glyph is not a name', { icon: 3 }, 'rail.icon is not a glyph name'],
    [
      'an entry whose name is blank',
      { icon: 'layers', label: ' ' },
      'rail.label is not a non-empty string',
    ],
    [
      'an entry whose place is not a number',
      { icon: 'layers', order: 'first' },
      'rail.order is not a finite number',
    ],
    [
      'an entry whose place is not finite',
      { icon: 'layers', order: Number.POSITIVE_INFINITY },
      'rail.order is not a finite number',
    ],
    ['a rail that is a list', [], 'rail is neither absent, true, nor an entry'],
    ['a rail that is false', false, 'rail is neither absent, true, nor an entry'],
  ])('refuses %s', (_name, rail, expected) => {
    expect(problemsOf(contribution({ rail }))).toContain(expected);
  });
});

// The panel (P1a, a minor addition to version 1): tools a plugin brings to the bottom panel, and how the sessions it opens in a tool of the host read. Admission checks the shape the host
// draws from; what a body or a card does is the boundary's.
describe('admit: the panel (a minor addition to version 1)', () => {
  const tool = (patch: Loose = {}): Loose => ({
    label: 'Metrics',
    icon: 'box',
    order: 30,
    Body: () => null,
    ...patch,
  });
  const withPanel = (panel: unknown) => contribution({ panel });

  it('admits a tool with its words, its glyph, its place and its body; with a card and a way to start a session', () => {
    for (const panel of [
      { tools: { metrics: tool() } },
      { tools: { metrics: tool({ order: undefined }) } },
      {
        tools: {
          metrics: tool({
            card: () => undefined,
            newSession: { label: 'New stream', open: () => undefined },
          }),
        },
      },
      { tools: { metrics: tool(), other: tool({ label: 'Other' }) } },
      { sessions: { logs: { card: () => undefined } } },
      { sessions: { logs: {} } },
      { tools: { metrics: tool() }, sessions: { logs: { card: () => undefined } } },
      {},
      { tools: {} },
    ]) {
      expect(problemsOf(withPanel(panel)), JSON.stringify(Object.keys(panel))).toEqual([]);
    }
  });

  it('admits a bundle written before the panel, with no panel at all, and hands back its own object', () => {
    const value = contribution();
    expect(Object.hasOwn(value, 'panel')).toBe(false);
    expect(admit(exportsOf(value))).toMatchObject({ ok: true, contribution: value });
    expect(admit(exportsOf(withPanel(undefined))).ok).toBe(true);
    const panel: PanelV1 = {
      sessions: {
        terminal: { useMenuOutlet: () => undefined },
        anotherTool: { card: () => undefined },
      },
    };
    expect(admit(exportsOf(withPanel(panel))).ok).toBe(true);
    // @ts-expect-error A Logs session cannot declare the resource terminal's owner hook.
    const misplaced: PanelV1 = { sessions: { logs: { useMenuOutlet: () => undefined } } };
    expect(admit(exportsOf(withPanel(misplaced))).ok).toBe(false);
  });

  it.each([
    ['a panel that is not an object', 3, 'panel is not an object'],
    ['a panel that is a list', [], 'panel is not an object'],
    ['tools that are a list', { tools: [] }, 'panel.tools is not an object'],
    [
      'a tool that is not an object',
      { tools: { metrics: 3 } },
      'panel.tools.metrics is not an object',
    ],
    [
      'a tool with no label',
      { tools: { metrics: tool({ label: ' ' }) } },
      'panel.tools.metrics.label is not a non-empty string',
    ],
    [
      'a tool with no glyph',
      { tools: { metrics: tool({ icon: undefined }) } },
      'panel.tools.metrics.icon is not a glyph name',
    ],
    [
      'a tool whose place is not finite',
      { tools: { metrics: tool({ order: Number.NaN }) } },
      'panel.tools.metrics.order is not a finite number',
    ],
    [
      'a tool with no body',
      { tools: { metrics: tool({ Body: undefined }) } },
      'panel.tools.metrics.Body is not a function',
    ],
    [
      'a tool whose card is not a function',
      { tools: { metrics: tool({ card: {} }) } },
      'panel.tools.metrics.card is not a function',
    ],
    [
      'a tool whose way to start a session has no words',
      { tools: { metrics: tool({ newSession: { open: () => undefined } }) } },
      'panel.tools.metrics.newSession needs a label and an open function',
    ],
    [
      'a tool whose way to start a session cannot open',
      { tools: { metrics: tool({ newSession: { label: 'New' } }) } },
      'panel.tools.metrics.newSession needs a label and an open function',
    ],
    [
      'a tool id with a colon (the host makes the id the panel knows it by, with the plugin before it)',
      { tools: { 'a:b': tool() } },
      'panel.tools.a:b is not a tool id: no colon, not empty',
    ],
    ['sessions that are a list', { sessions: [] }, 'panel.sessions is not an object'],
    [
      'a session kind that is not an object',
      { sessions: { logs: 3 } },
      'panel.sessions.logs is not an object',
    ],
    [
      'a session card that is not a function',
      { sessions: { logs: { card: 'x' } } },
      'panel.sessions.logs.card is not a function',
    ],
    [
      'a terminal menu hook that is not a function',
      { sessions: { terminal: { useMenuOutlet: 1 } } },
      'panel.sessions.terminal.useMenuOutlet must be a terminal session hook',
    ],
    [
      'a terminal hook declared on a different tool',
      { sessions: { logs: { useMenuOutlet: () => undefined } } },
      'panel.sessions.logs.useMenuOutlet must be a terminal session hook',
    ],
  ])('refuses %s', (_name, panel, expected) => {
    expect(problemsOf(withPanel(panel))).toContain(expected);
  });

  it('allows a plugin two tools of its own, and refuses a third (ch16 S114: a plugin-specific tool needs the owner\'s approval and stays under the limit of two; the mock\'s harness: "panelTools limit is 2")', () => {
    expect(problemsOf(withPanel({ tools: { a: tool(), b: tool() } }))).toEqual([]);
    expect(problemsOf(withPanel({ tools: { a: tool(), b: tool(), c: tool() } }))).toContain(
      'panel.tools has 3 tools: a plugin brings at most 2',
    );
  });
});

// The palette's providers (C1c, a minor addition to version 1; the rule is at the head of `v1.ts`): providers of results a plugin brings to the command palette, and the commands their rows may name. Admission checks the
// declaration the host registers from, and refuses a malformed one by name; the ROWS a provider answers are read while the palette runs (`paletteRows.test.ts`), not here.
describe('admit: the palette providers (a minor addition to version 1)', () => {
  const match = (patch: Loose = {}): Loose => ({
    kind: 'match',
    section: 'Pages',
    match: () => [],
    ...patch,
  });
  const search = (patch: Loose = {}): Loose => ({
    kind: 'search',
    section: 'Things',
    search: async () => [],
    ...patch,
  });
  const withPalette = (palette: unknown) => contribution({ palette });

  it('admits a provider of each kind, with a filter and a scope test, a command, and a palette with nothing in it', () => {
    for (const palette of [
      { providers: { pages: match() } },
      { providers: { things: search() } },
      {
        providers: {
          pages: match({ filter: 'commands' }),
          things: search({ filter: 'goto', supports: () => true }),
        },
      },
      { providers: { pages: match() }, commands: { reset: { run: () => undefined } } },
      { commands: { reset: { run: async () => ({ ok: false, reason: 'No.' }) } } },
      { providers: {} },
      {},
    ]) {
      expect(problemsOf(withPalette(palette)), JSON.stringify(Object.keys(palette))).toEqual([]);
    }
  });

  // Both directions of the contract. The older contract has no `palette`: a bundle written against it is admitted by this host, and is drawn as before. A bundle written against this one is the older contract and one member
  // more, which a host that predates it never reads (its admission has never refused a member it does not know, so it admits the bundle and registers nothing of the palette).
  describe('a plugin built against the older contract, and one built against this, load in either host', () => {
    const older = (): Loose => {
      const { palette: _palette, ...rest } = contribution({ palette: undefined });
      return rest;
    };

    it('this host admits a bundle written before the palette, with no palette at all, and hands back its own object', () => {
      const value = older();
      expect(Object.hasOwn(value, 'palette')).toBe(false);
      expect(admit(exportsOf(value))).toMatchObject({ ok: true, contribution: value });
      expect(admit(exportsOf(withPalette(undefined))).ok).toBe(true);
    });

    it('a host that predates the palette admits a bundle that has one: what it reads is the same, member for member, and the palette is the only member it does not', () => {
      const palette = {
        providers: { pages: match(), things: search() },
        commands: { reset: { run: () => undefined } },
      };
      const newer = contribution({ palette });
      // The bundle as the older contract wrote it: the same object without the member, which is all a host that predates it sees. Its members are the six of the contract before this one.
      const { palette: _palette, ...before } = newer;
      const READ_BEFORE = ['plugin', 'rail', 'panel', 'sidebar', 'pages', 'home'];

      expect(Object.keys(newer).filter((name) => !READ_BEFORE.includes(name))).toEqual(['palette']);
      expect(Object.keys(before).filter((name) => !READ_BEFORE.includes(name))).toEqual([]);
      for (const name of Object.keys(before)) {
        expect(newer[name], name).toBe(before[name]);
      }

      expect(admit(exportsOf(before)).ok).toBe(true);
      expect(admit(exportsOf(newer)).ok).toBe(true);
      // The verdict on everything else does not depend on the member: a bundle that is wrong in an older way is wrong with it and without it, in the same words.
      expect(problemsOf({ ...newer, home: 'nowhere' })).toEqual(
        problemsOf({ ...before, home: 'nowhere' }),
      );
    });

    it('is the same in types, both ways: a bundle of the older contract is a contribution, and a contribution is a bundle of the older contract with a member more', () => {
      type Older = Omit<ContributionV1, 'palette'>;
      const sidebarOf: ContributionV1['sidebar'] = {
        label: 'Acme navigation',
        title: 'Acme',
        nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box' }],
      };
      const pageOf = {
        kind: 'list',
        definition: {
          title: 'Widgets',
          nouns: { one: 'Widget', other: 'Widgets' },
          columns: [],
          lines: 1,
          getRowKey: () => 'k',
          searchText: () => 't',
        },
        usePage: () => ({
          frame: { tab: { title: 'Widgets', icon: 'box' }, path: [] },
          source: {
            state: { kind: 'ready' },
            rows: [],
            complete: true,
            refreshing: false,
            refresh: async () => undefined,
          },
        }),
      } satisfies ContributionV1['pages'][string];
      const before: Older = {
        plugin: { name: 'Acme' },
        sidebar: sidebarOf,
        pages: { widgets: pageOf },
        home: 'widgets',
      };
      const asNew: ContributionV1 = before;
      const newer: ContributionV1 = {
        ...before,
        palette: { providers: { pages: { kind: 'match', section: 'Pages', match: () => [] } } },
      };
      const asOlder: Older = newer;

      expect(asNew.palette).toBeUndefined();
      expect(asOlder.home).toBe('widgets');
    });
  });

  it.each([
    ['a palette that is not an object', 3, 'palette is not an object'],
    ['a palette that is a list', [], 'palette is not an object'],
    ['providers that are a list', { providers: [] }, 'palette.providers is not an object'],
    [
      'a provider that is not an object',
      { providers: { pages: 3 } },
      'palette.providers.pages is not an object',
    ],
    [
      'a provider of a kind this version does not know',
      { providers: { pages: match({ kind: 'tree' }) } },
      'palette.providers.pages.kind is "tree", and this version draws "match" and "search" providers',
    ],
    [
      'a provider with no kind',
      { providers: { pages: match({ kind: undefined }) } },
      'palette.providers.pages.kind is "undefined", and this version draws "match" and "search" providers',
    ],
    [
      'a provider with no section',
      { providers: { pages: match({ section: ' ' }) } },
      'palette.providers.pages.section is not a non-empty string of at most 40 characters',
    ],
    [
      'a provider whose section is too long',
      { providers: { pages: match({ section: 'x'.repeat(41) }) } },
      'palette.providers.pages.section is not a non-empty string of at most 40 characters',
    ],
    [
      'a filter that is neither of the two',
      { providers: { pages: match({ filter: 'tabs' }) } },
      'palette.providers.pages.filter is neither "goto" nor "commands"',
    ],
    [
      'a scope test that is not a function',
      { providers: { pages: match({ supports: true }) } },
      'palette.providers.pages.supports is not a function',
    ],
    [
      'a match provider with no match',
      { providers: { pages: match({ match: undefined }) } },
      'palette.providers.pages.match is not a function',
    ],
    [
      'a match provider that also searches',
      { providers: { pages: match({ search: async () => [] }) } },
      'palette.providers.pages has both match and search: a provider answers one way',
    ],
    [
      'a search provider with no search',
      { providers: { things: search({ search: undefined }) } },
      'palette.providers.things.search is not a function',
    ],
    [
      'a search provider that also matches',
      { providers: { things: search({ match: () => [] }) } },
      'palette.providers.things has both match and search: a provider answers one way',
    ],
    [
      "a provider id with a colon (the palette makes the id it knows a provider by from the plugin's id and this one, joined with a colon)",
      { providers: { 'a:b': match() } },
      'palette.providers.a:b is not a provider id: no colon, not empty, at most 64 characters',
    ],
    [
      'a provider id that is too long',
      { providers: { [`p${'x'.repeat(64)}`]: match() } },
      `palette.providers."p${'x'.repeat(63)}…" is not a provider id: no colon, not empty, at most 64 characters`,
    ],
    ['commands that are a list', { commands: [] }, 'palette.commands is not an object'],
    [
      'a command that is not an object',
      { commands: { reset: 3 } },
      'palette.commands.reset is not an object',
    ],
    [
      'a command that cannot run',
      { commands: { reset: {} } },
      'palette.commands.reset.run is not a function',
    ],
    [
      'a command id with a colon',
      { commands: { 'a:b': { run: () => undefined } } },
      'palette.commands.a:b is not a command id: no colon, not empty, at most 64 characters',
    ],
    [
      'an observed resource target that cannot run',
      { resourceTarget: {} },
      'palette.resourceTarget is not a function',
    ],
  ])('refuses %s, and names it', (_name, palette, expected) => {
    expect(problemsOf(withPalette(palette))).toContain(expected);
  });

  it('allows a plugin four providers, and refuses a fifth: the palette asks at most eight asynchronous providers for all the plugins together', () => {
    const four = { a: match(), b: match(), c: search(), d: search() };
    expect(problemsOf(withPalette({ providers: four }))).toEqual([]);
    expect(problemsOf(withPalette({ providers: { ...four, e: search() } }))).toContain(
      'palette.providers has 5 providers: a plugin brings at most 4',
    );
  });

  it('is not made refuse by what it does not read: another member beside the palette, written by a newer contract, is not its business', () => {
    expect(
      problemsOf(contribution({ palette: { providers: { pages: match() }, somethingNewer: 1 } })),
    ).toEqual([]);
  });
});

// The scope a person chooses (SC1, a minor addition to version 1, on the terms of the connection marker; the rule is at the head of `v1.ts`): `scopes` is a NEW optional member of the contribution, the dimensions a person narrows a connection by, in the plugin's words. A host that predates
// it never reads it, so it draws no control and tells no page a choice. Admission checks the declaration the host draws the control from, and refuses a malformed one by name; what a plugin's frames say of a dimension (`dimension`, `cue` on a face) is read where the lane is made (`connectionName.test.ts`).
describe('admit: the scope dimensions (SC1, a minor addition to version 1)', () => {
  const WORDS = { all: 'All zones', other: 'zones', search: 'Search zones', empty: 'No zones' };
  const zones = (patch: Loose = {}): Loose => ({
    dimension: 'zone',
    label: 'Zones',
    icon: 'layers',
    words: { ...WORDS },
    ...patch,
  });
  const tiers = (patch: Loose = {}): Loose => ({
    dimension: 'tier',
    label: 'Tiers',
    icon: 'layers',
    words: { all: 'All tiers', other: 'tiers', search: 'Search tiers', empty: 'No tiers' },
    select: 'one',
    ...patch,
  });
  const withScopes = (scopes: unknown) => contribution({ scopes });

  it("admits one dimension, two (one that takes several values and one that takes one), one that says it takes several, and none, and hands back the plugin's own object", () => {
    for (const scopes of [
      [zones()],
      [zones(), tiers()],
      [zones({ select: 'many' })],
      [tiers({ select: 'one' })],
      [],
    ]) {
      const value = withScopes(scopes);
      expect(problemsOf(value), JSON.stringify(scopes.map((each) => each.dimension))).toEqual([]);
      expect(admit(exportsOf(value))).toMatchObject({ ok: true, contribution: value });
    }
  });

  it('admits each text at its limit: a name of 64 characters, a label of 40, a word of every value of 24, of several of 20, of the search and of none of 40', () => {
    const words = {
      all: 'a'.repeat(24),
      other: 'o'.repeat(20),
      search: 's'.repeat(40),
      empty: 'e'.repeat(40),
    };

    expect(
      problemsOf(withScopes([zones({ dimension: 'z'.repeat(64), label: 'l'.repeat(40), words })])),
    ).toEqual([]);
  });

  // Both directions of the contract. The older contract has no `scopes`: a bundle written against it is admitted by this host and drawn as before. A bundle written against this one is the older contract and one member more, which a host that predates it never reads.
  describe('a plugin built against the older contract, and one built against this, load in either host', () => {
    const older = (): Loose => {
      const { scopes: _scopes, ...rest } = contribution({ scopes: undefined });
      return rest;
    };

    it('this host admits a bundle written before the scopes, with no scopes at all, and hands back its own object', () => {
      const value = older();
      expect(Object.hasOwn(value, 'scopes')).toBe(false);
      expect(admit(exportsOf(value))).toMatchObject({ ok: true, contribution: value });
      expect(admit(exportsOf(withScopes(undefined))).ok).toBe(true);
    });

    it('a host that predates the scopes admits a bundle that has them: what it reads is the same, member for member, and `scopes` is the only member it does not', () => {
      const newer = contribution({ scopes: [zones()] });
      // The bundle as the older contract wrote it: the same object without the member, which is all a host that predates it sees.
      const { scopes: _scopes, ...before } = newer;
      const READ_BEFORE = [
        'plugin',
        'rail',
        'panel',
        'palette',
        'sidebar',
        'pages',
        'home',
        'landing',
      ];

      expect(Object.keys(newer).filter((name) => !READ_BEFORE.includes(name))).toEqual(['scopes']);
      expect(Object.keys(before).filter((name) => !READ_BEFORE.includes(name))).toEqual([]);
      for (const name of Object.keys(before)) {
        expect(newer[name], name).toBe(before[name]);
      }

      expect(admit(exportsOf(before)).ok).toBe(true);
      expect(admit(exportsOf(newer)).ok).toBe(true);
      // The verdict on everything else does not depend on the member: a bundle that is wrong in an older way is wrong with it and without it, in the same words.
      expect(problemsOf({ ...newer, home: 'nowhere' })).toEqual(
        problemsOf({ ...before, home: 'nowhere' }),
      );
    });

    it('is the same in types, both ways: a bundle of the older contract is a contribution, and a contribution is a bundle of the older contract with a member more', () => {
      type Older = Omit<ContributionV1, 'scopes'>;
      const sidebarOf: ContributionV1['sidebar'] = {
        label: 'Acme navigation',
        title: 'Acme',
        nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box' }],
      };
      const pageOf = {
        kind: 'list',
        definition: {
          title: 'Widgets',
          nouns: { one: 'Widget', other: 'Widgets' },
          columns: [],
          lines: 1,
          getRowKey: () => 'k',
          searchText: () => 't',
        },
        usePage: () => ({
          frame: { tab: { title: 'Widgets', icon: 'box' }, path: [] },
          source: {
            state: { kind: 'ready' },
            rows: [],
            complete: true,
            refreshing: false,
            refresh: async () => undefined,
          },
        }),
      } satisfies ContributionV1['pages'][string];
      const dimension: ScopeDimensionV1 = {
        dimension: 'zone',
        label: 'Zones',
        icon: 'layers',
        words: { all: 'All zones', other: 'zones', search: 'Search zones', empty: 'No zones' },
      };
      const before: Older = {
        plugin: { name: 'Acme' },
        sidebar: sidebarOf,
        pages: { widgets: pageOf },
        home: 'widgets',
      };
      const asNew: ContributionV1 = before;
      const newer: ContributionV1 = {
        ...before,
        scopes: [dimension, { ...dimension, dimension: 'tier', select: 'one' }],
      };
      const asOlder: Older = newer;

      expect(asNew.scopes).toBeUndefined();
      expect(asOlder.home).toBe('widgets');
    });
  });

  it.each([
    ['scopes that are not a list', {}, 'scopes is not a list'],
    ['scopes that are a text', 'zone', 'scopes is not a list'],
    ['a dimension that is not an object', [3], 'scopes[0] is not an object'],
    ['a dimension that is a list', [[]], 'scopes[0] is not an object'],
    [
      'a dimension with no name',
      [zones({ dimension: undefined })],
      'scopes[0].dimension is not a non-empty string of at most 64 characters',
    ],
    [
      'a dimension whose name is blank',
      [zones({ dimension: ' ' })],
      'scopes[0].dimension is not a non-empty string of at most 64 characters',
    ],
    [
      'a dimension whose name is not text',
      [zones({ dimension: 7 })],
      'scopes[0].dimension is not a non-empty string of at most 64 characters',
    ],
    [
      'a dimension whose name is too long',
      [zones({ dimension: 'z'.repeat(65) })],
      'scopes[0].dimension is not a non-empty string of at most 64 characters',
    ],
    [
      'a dimension with no label',
      [zones({ label: ' ' })],
      'scopes[0].label is not a non-empty string of at most 40 characters',
    ],
    [
      'a dimension whose label is too long',
      [zones({ label: 'l'.repeat(41) })],
      'scopes[0].label is not a non-empty string of at most 40 characters',
    ],
    [
      'a dimension with no glyph',
      [zones({ icon: undefined })],
      'scopes[0].icon is not a glyph name of at most 64 characters',
    ],
    [
      'a dimension whose glyph name is too long',
      [zones({ icon: 'i'.repeat(65) })],
      'scopes[0].icon is not a glyph name of at most 64 characters',
    ],
    [
      'a dimension whose glyph the kit does not have: the kit draws only its own, and a glyph it does not know throws where the lane draws it',
      [zones({ icon: 'nowhere' })],
      'scopes[0].icon "nowhere" is not a glyph the kit has',
    ],
    [
      'a dimension whose glyph is a name of 64 characters that the kit does not have',
      [zones({ icon: 'i'.repeat(64) })],
      `scopes[0].icon "${'i'.repeat(64)}" is not a glyph the kit has`,
    ],
    [
      'a dimension with no words',
      [zones({ words: undefined })],
      'scopes[0].words is not an object',
    ],
    ['words that are a list', [zones({ words: [] })], 'scopes[0].words is not an object'],
    [
      'no word for every value',
      [zones({ words: { ...WORDS, all: undefined } })],
      'scopes[0].words.all is not a non-empty string of at most 24 characters',
    ],
    [
      'a word for every value that does not fit the face (24 characters)',
      [zones({ words: { ...WORDS, all: 'a'.repeat(25) } })],
      'scopes[0].words.all is not a non-empty string of at most 24 characters',
    ],
    [
      'no word for several',
      [zones({ words: { ...WORDS, other: ' ' } })],
      'scopes[0].words.other is not a non-empty string of at most 20 characters',
    ],
    [
      'a word for several that does not fit after a count (20 characters)',
      [zones({ words: { ...WORDS, other: 'o'.repeat(21) } })],
      'scopes[0].words.other is not a non-empty string of at most 20 characters',
    ],
    [
      'no word for the search',
      [zones({ words: { ...WORDS, search: 3 } })],
      'scopes[0].words.search is not a non-empty string of at most 40 characters',
    ],
    [
      'a word for the search that is too long',
      [zones({ words: { ...WORDS, search: 's'.repeat(41) } })],
      'scopes[0].words.search is not a non-empty string of at most 40 characters',
    ],
    [
      'no word for none',
      [zones({ words: { ...WORDS, empty: '' } })],
      'scopes[0].words.empty is not a non-empty string of at most 40 characters',
    ],
    [
      'a word for none that is too long',
      [zones({ words: { ...WORDS, empty: 'e'.repeat(41) } })],
      'scopes[0].words.empty is not a non-empty string of at most 40 characters',
    ],
    [
      'a choice of how many that is neither',
      [zones({ select: 'several' })],
      'scopes[0].select is neither "one" nor "many"',
    ],
    [
      'a choice of how many that is null',
      [zones({ select: null })],
      'scopes[0].select is neither "one" nor "many"',
    ],
    [
      "the second dimension's own fault, by its place",
      [zones(), tiers({ label: '' })],
      'scopes[1].label is not a non-empty string of at most 40 characters',
    ],
  ])('refuses %s, and names it', (_name, scopes, expected) => {
    expect(problemsOf(withScopes(scopes))).toContain(expected);
  });

  // A list read with `forEach` skips a hole, so `scopes: Array(1)` was admitted with no dimension read at all (a plugin's bundle is data a module wrote, not JSON: it can have holes). An entry that is not there is an entry that is not an object, by its place.
  it('refuses a hole where a dimension should be, and names its place: a missing entry is not an entry that was skipped', () => {
    const second = new Array<unknown>(2);
    second[0] = zones();
    const first = new Array<unknown>(2);
    first[1] = tiers();

    expect(problemsOf(withScopes(new Array<unknown>(1)))).toEqual(['scopes[0] is not an object']);
    expect(problemsOf(withScopes(second))).toEqual(['scopes[1] is not an object']);
    expect(problemsOf(withScopes(first))).toEqual(['scopes[0] is not an object']);
    expect(problemsOf(withScopes([]))).toEqual([]);
  });

  it('reads no more than the entries it can name, whatever the length of the list: a list of a billion holes is refused by its count and by its first two entries', () => {
    expect(problemsOf(withScopes(new Array<unknown>(1_000_000_000)))).toEqual([
      'scopes has 1000000000 dimensions: a plugin brings at most 2',
      'scopes[0] is not an object',
      'scopes[1] is not an object',
    ]);
  });

  it('allows a plugin two dimensions and refuses a third: the lane has two faces at most', () => {
    const third = {
      dimension: 'band',
      label: 'Bands',
      icon: 'layers',
      words: { all: 'All bands', other: 'bands', search: 'Search bands', empty: 'No bands' },
    };

    expect(problemsOf(withScopes([zones(), tiers()]))).toEqual([]);
    expect(problemsOf(withScopes([zones(), tiers(), third]))).toContain(
      'scopes has 3 dimensions: a plugin brings at most 2',
    );
  });

  it('refuses two dimensions with one name, and says which: a choice is kept for a dimension by its name', () => {
    expect(problemsOf(withScopes([zones(), zones({ label: 'Zones again' })]))).toEqual([
      'scopes[1].dimension "zone" is used twice',
    ]);
  });

  it('says every fault of a dimension, not the first only, and names the place of each', () => {
    expect(problemsOf(withScopes([zones({ label: '', icon: 3 }), tiers({ words: {} })]))).toEqual([
      'scopes[0].label is not a non-empty string of at most 40 characters',
      'scopes[0].icon is not a glyph name of at most 64 characters',
      'scopes[1].words.all is not a non-empty string of at most 24 characters',
      'scopes[1].words.other is not a non-empty string of at most 20 characters',
      'scopes[1].words.search is not a non-empty string of at most 40 characters',
      'scopes[1].words.empty is not a non-empty string of at most 40 characters',
    ]);
  });

  it("is not made refuse by what it does not read: another member beside a dimension's own, written by a newer contract, is not its business", () => {
    expect(
      problemsOf(
        withScopes([zones({ somethingNewer: 1, words: { ...WORDS, somethingNewer: 1 } })]),
      ),
    ).toEqual([]);
  });
});

// The default sort of a list (K3a) is a minor addition to version 1, on the terms of the connection marker (the rule is at the head of `v1.ts`): `defaultSort` is a NEW optional member of a list page's definition, and a host that predates it
// never reads it, so it draws the list unsorted. Admission does not read it at all: the page reads it where it is used (`ui-next/page/sort.ts`) and takes one that is not a sort of a column that sorts for no default.
describe("admit: the list's default sort (a minor addition to version 1)", () => {
  const withDefault = (defaultSort: unknown) =>
    contribution({ pages: { widgets: page({ definition: definition({ defaultSort }) }) } });

  it("admits a list with a default sort and hands back the plugin's own object", () => {
    const value = withDefault({ column: 'name', direction: 'descending' });
    expect(admit(exportsOf(value))).toMatchObject({ ok: true, contribution: value });
  });

  it('is not made refuse by a default sort that is not valid, whatever its shape: it is read where it is used, and a default that names no column that sorts is no default there', () => {
    for (const defaultSort of [
      3,
      'name',
      null,
      [],
      {},
      { column: 'name' },
      { column: 'name', direction: 'asc' },
      { column: 7, direction: 'ascending' },
      { column: 'gone', direction: 'descending' },
    ]) {
      expect(problemsOf(withDefault(defaultSort)), JSON.stringify(defaultSort)).toEqual([]);
    }
  });

  describe('a plugin built against the older contract, and one built against this, load in either host', () => {
    it('this host admits a bundle written before the default sort, whose lists carry none, and hands back its own object', () => {
      const value = contribution();
      expect(JSON.stringify(value.pages)).not.toContain('defaultSort');
      expect(admit(exportsOf(value))).toMatchObject({ ok: true, contribution: value });
    });

    it("a host that predates the default sort admits a bundle that has one: what it reads of a list's definition is the same, member for member, and `defaultSort` is the only member it does not", () => {
      const READ_BEFORE = [
        'title',
        'nouns',
        'tile',
        'commands',
        'columns',
        'lines',
        'getRowKey',
        'searchText',
      ];
      const newer = definition({ defaultSort: { column: 'name', direction: 'ascending' } });
      const { defaultSort: _defaultSort, ...before } = newer;

      expect(Object.keys(newer).filter((name) => !READ_BEFORE.includes(name))).toEqual([
        'defaultSort',
      ]);
      expect(Object.keys(before).filter((name) => !READ_BEFORE.includes(name))).toEqual([]);
      for (const name of Object.keys(before)) {
        expect(newer[name], name).toBe(before[name]);
      }

      const listed = (patch: Loose) =>
        contribution({ pages: { widgets: page({ definition: patch }) } });
      expect(problemsOf(listed(before))).toEqual([]);
      expect(problemsOf(listed(newer))).toEqual([]);
      // The verdict on everything else does not depend on the member: a list that is wrong in an older way is wrong with it and without it, in the same words.
      expect(problemsOf(listed({ ...newer, lines: 3 }))).toEqual(
        problemsOf(listed({ ...before, lines: 3 })),
      );
      expect(problemsOf(listed({ ...newer, columns: [] }))).toEqual(
        problemsOf(listed({ ...before, columns: [] })),
      );
    });

    it('is the same in types, both ways: a definition of the older contract is a definition, and a definition is one of the older contract with a member more', () => {
      type Row = { readonly name: string };
      type Older = Omit<ListPageDefinition<Row>, 'defaultSort'>;
      const older: Older = {
        title: 'Widgets',
        nouns: { one: 'Widget', other: 'Widgets' },
        columns: [
          {
            id: 'name',
            header: 'Name',
            fit: 'flex',
            cell: (row) => row.name,
            sortKey: (row) => row.name,
          },
        ],
        lines: 1,
        getRowKey: (row) => row.name,
        searchText: (row) => row.name,
      };
      const asNew: ListPageDefinition<Row> = older;
      const newer: ListPageDefinition<Row> = {
        ...older,
        defaultSort: { column: 'name', direction: 'descending' },
      };
      const asOlder: Older = newer;

      expect(asNew.defaultSort).toBeUndefined();
      expect(asOlder.title).toBe('Widgets');
      expect(newer.defaultSort).toEqual({ column: 'name', direction: 'descending' });
    });
  });
});
