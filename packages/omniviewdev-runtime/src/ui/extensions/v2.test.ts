// @vitest-environment node
import path from 'node:path';
import ts from 'typescript';
import { describe, expect, it } from 'vitest';
import * as sdk from './v2.js';

describe('@omniviewdev/runtime/ui/extensions/v2', () => {
  it('exports only literal author builders, the points of the host and the outlet presenters', () => {
    expect(Object.keys(sdk).sort()).toEqual([
      'defineOffer',
      'definePlugin',
      'definePoint',
      'defineProtocol',
      'defineView',
      'hostPoints',
      'menuOutlet',
      'outlet',
      'tabOutlet',
      'types',
    ]);
  });

  it('declares one reference for each point of the host, with the protocol the catalogue publishes for it', () => {
    const fields = {
      plugin: 'string',
      connection: 'string',
      resourceType: 'string',
      resourceKey: 'string',
      provider: 'string',
      type: 'string',
      id: 'string',
      name: 'string',
      scope: 'list',
      version: 'string',
    };
    const resource = (name: string, label: string, kind: string) => ({
      owner: 'host',
      id: name,
      label,
      placement: name,
      protocol: {
        id: `host/${name}@1`,
        published: true,
        kind,
        fields,
        optional: Object.keys(fields).slice(2),
      },
    });
    expect(sdk.hostPoints).toEqual({
      resourceTab: resource('resource-tab', 'Resource tab', 'view'),
      resourceItem: resource('resource-item', 'Resource item', 'menu'),
      resourceSection: resource('resource-section', 'Resource section', 'section'),
      resourcePanel: resource('resource-panel', 'Resource panel', 'view'),
      connectionPanel: {
        owner: 'host',
        id: 'connection-panel',
        label: 'Connection panel',
        placement: 'connection-panel',
        protocol: {
          id: 'host/connection-panel@1',
          published: true,
          kind: 'view',
          fields: { plugin: 'string', connection: 'string' },
          optional: [],
        },
      },
      statusBar: {
        owner: 'host',
        id: 'status-bar',
        label: 'Status bar',
        placement: 'status-bar',
        protocol: {
          id: 'host/status-item@1',
          published: true,
          kind: 'item',
          fields: {
            plugin: 'string',
            connection: 'string',
            resourceType: 'string',
            resourceKey: 'string',
          },
          optional: ['plugin', 'connection', 'resourceType', 'resourceKey'],
        },
      },
      topBar: {
        owner: 'host',
        id: 'top-bar',
        label: 'Top bar',
        placement: 'top-bar',
        protocol: {
          id: 'host/top-item@1',
          published: true,
          kind: 'item',
          fields: {
            plugin: 'string',
            connection: 'string',
            resourceType: 'string',
            resourceKey: 'string',
          },
          optional: ['plugin', 'connection', 'resourceType', 'resourceKey'],
        },
      },
      listColumn: {
        owner: 'host',
        id: 'list-column',
        label: 'List column',
        placement: 'list-column',
        protocol: { id: 'host/column@1', published: true, kind: 'cell', fields: {}, optional: [] },
      },
    });
    for (const point of Object.values(sdk.hostPoints)) {
      expect(
        [point, point.protocol, point.protocol.fields, point.protocol.optional].every(
          Object.isFrozen,
        ),
      ).toBe(true);
    }
  });

  const widgets = { type: { provider: 'acme', type: 'widgets:/cogs' } } as const;

  it('keeps what an author wrote, with the point as its one binding: the packager lowers it', () => {
    const lent = sdk.types({ owner: 'kubernetes', provider: 'kubernetes', type: 'k8s:/nodes' });
    const column = sdk.defineOffer(sdk.hostPoints.listColumn, {
      label: 'Node',
      value: { linked: lent },
      when: { type: [widgets.type, lent], labels: { pool: 'a' } },
    });
    expect(column).toEqual({
      protocol: sdk.hostPoints.listColumn.protocol,
      targets: [sdk.hostPoints.listColumn],
      requests: [],
      label: 'Node',
      value: { linked: lent },
      when: { type: [widgets.type, lent], labels: { pool: 'a' } },
    });
    expect(sdk.defineOffer(sdk.hostPoints.topBar, { label: 'Alerts' })).toEqual({
      protocol: sdk.hostPoints.topBar.protocol,
      targets: [sdk.hostPoints.topBar],
      label: 'Alerts',
      requests: [],
    });
  });

  it('preserves protocol, point and descriptor data without registering anything', () => {
    const protocol = sdk.defineProtocol('owner/inspector@1', {
      kind: 'view',
      fields: { count: 'number' },
      optional: ['count'],
    });
    expect(protocol).toEqual({
      id: 'owner/inspector@1',
      published: false,
      kind: 'view',
      fields: { count: 'number' },
      optional: ['count'],
    });
    const point = sdk.definePoint('owner', 'inspectors', protocol, {
      label: 'Inspectors',
      placement: 'detail-tab',
    });
    expect(point).toEqual({
      owner: 'owner',
      id: 'inspectors',
      protocol,
      label: 'Inspectors',
      placement: 'detail-tab',
    });
    const edges = sdk.defineOffer(point, {
      label: 'Edges',
      requests: ['count'],
      when: { linked: 'edges', facts: { count: 0 } },
      linked: ['edges'],
    });
    expect(edges).toEqual({
      protocol,
      label: 'Edges',
      requests: ['count'],
      linked: ['edges'],
      when: { linked: 'edges', facts: { count: 0 } },
      targets: [point],
    });
    const descriptor = { id: 'peer', offers: { edges } } as const;
    expect(sdk.definePlugin(descriptor)).toBe(descriptor);
  });

  it('returns only the local point ID and the supplied owner context; does not walk or load data', () => {
    const context = Object.defineProperty({ kind: 'Resource' }, 'count', {
      get: () => {
        throw new Error('unexpected projection');
      },
    });
    const fields = { kind: 'string', count: 'number' } as const;
    const tabs = sdk.definePoint(
      'owner',
      'tabs',
      sdk.defineProtocol('owner/tab@1', { kind: 'view', fields, optional: ['count'] }),
      { label: 'Tabs', placement: 'detail-tab' },
    );
    const actions = sdk.definePoint(
      'owner',
      'actions',
      sdk.defineProtocol('owner/menu@1', { kind: 'menu', fields, optional: ['count'] }),
      { label: 'Actions', placement: 'context-menu' },
    );
    const section = sdk.definePoint(
      'owner',
      'usage',
      sdk.defineProtocol('owner/usage@1', {
        kind: 'section',
        fields: { used: 'number', capacity: 'number' },
        schema: { label: 'string', value: 'string' },
      }),
      { label: 'Usage', placement: 'overview-section' },
    );
    const usage = { used: 0, capacity: 1 };
    expect(sdk.outlet(section, usage)).toEqual({ point: 'usage', context: usage });
    for (const [placed, id] of [
      [sdk.tabOutlet(tabs, context), 'tabs'],
      [sdk.menuOutlet(actions, context), 'actions'],
    ] as const) {
      expect(Object.keys(placed).sort()).toEqual(['context', 'point']);
      expect(placed.point).toBe(id);
      expect(placed.context).toBe(context);
    }
  });

  it('checks author projections and negative declarations with strict optional properties and no ambient UI or Node types', () => {
    const fixture = path.resolve(
      import.meta.dirname,
      '../../../scripts/fixtures/extensions-v2-author.ts',
    );
    const program = ts.createProgram([fixture], {
      target: ts.ScriptTarget.ES2020,
      module: ts.ModuleKind.ESNext,
      moduleResolution: ts.ModuleResolutionKind.Bundler,
      strict: true,
      exactOptionalPropertyTypes: true,
      noEmit: true,
      types: [],
      lib: ['lib.es2020.d.ts'],
    });
    const diagnostics = ts.formatDiagnostics(ts.getPreEmitDiagnostics(program), {
      getCanonicalFileName: (name) => name,
      getCurrentDirectory: ts.sys.getCurrentDirectory,
      getNewLine: () => '\n',
    });
    expect(diagnostics).toBe('');
    // The compiler reads the whole library here. The limit is for a hang: how fast the machine is does not decide the result.
  }, 120_000);
});

describe('the five slips of an author', () => {
  // Each line holds one. The editor marks the member that is wrong, never the point, and names what an author reads there.
  const slips = [
    [
      "defineOffer(hostPoints.resourcePanel, { label: 'Limits', size: 'huge', when: { type: at } });",
      'size:',
      `Type '"huge"' is not assignable to type`,
    ],
    [
      "defineOffer(hostPoints.listColumn, { label: 'Pool', value: { label: 'pool' }, when: { serves: at } });",
      'when:',
      "Property 'type' is missing",
    ],
    [
      "defineOffer(hostPoints.resourceTab, { label: 'Tab', requets: ['name'] });",
      'requets:',
      "not assignable to type 'never'",
    ],
    [
      "defineOffer(hostPoints.resourceSection, { label: 'Card', requests: ['name'], when: { facts: { id: 'x' } } });",
      'id:',
      "not assignable to type 'never'",
    ],
    [
      "definePlugin({ id: 'a', offers: { tab, open: defineOffer(hostPoints.resourceItem, { label: 'Open', opens: 'tabb' }) } });",
      'open:',
      "Property 'opensNamesNoViewOfThisPlugin' is missing",
    ],
  ] as const;

  it('are each marked on the member that is wrong', () => {
    const file = path.resolve(import.meta.dirname, '../../../scripts/fixtures/__five_slips__.ts');
    const head = [
      "import { defineOffer, definePlugin, hostPoints, types } from '../../src/ui/extensions/v2.js';",
      "const at = types({ provider: 'kubernetes', type: 'k8s:/nodes' });",
      "const tab = defineOffer(hostPoints.resourceTab, { label: 'Tab' });",
    ];
    const source = [...head, ...slips.map(([line]) => line)].join('\n');
    const options: ts.CompilerOptions = {
      target: ts.ScriptTarget.ES2020,
      module: ts.ModuleKind.ESNext,
      moduleResolution: ts.ModuleResolutionKind.Bundler,
      strict: true,
      exactOptionalPropertyTypes: true,
      noEmit: true,
      types: [],
      lib: ['lib.es2020.d.ts'],
    };
    const host = ts.createCompilerHost(options);
    const read = host.getSourceFile.bind(host);
    host.getSourceFile = (name, language, ...rest) =>
      name === file
        ? ts.createSourceFile(name, source, language, true)
        : read(name, language, ...rest);
    host.fileExists = (name) => name === file || ts.sys.fileExists(name);
    const found = ts
      .getPreEmitDiagnostics(ts.createProgram([file], options, host))
      .map((diagnostic) => {
        const at = diagnostic.file!.getLineAndCharacterOfPosition(diagnostic.start!);
        const [line, member, says] = slips[at.line - head.length]!;
        return {
          slip: line,
          marked: at.character === line.indexOf(member),
          says: ts.flattenDiagnosticMessageText(diagnostic.messageText, '\n').includes(says),
        };
      });
    expect(found).toEqual(slips.map(([line]) => ({ slip: line, marked: true, says: true })));
  }, 120_000);
});

describe('the offers of a panel', () => {
  const pools = sdk.types({ provider: 'kubernetes', type: 'k8s:karpenter.sh/nodepools' });
  const tools = sdk.definePoint(
    'kubernetes',
    'tools',
    sdk.defineProtocol('kubernetes/tools@1', { kind: 'view', fields: {} }),
    { label: 'Tools', placement: 'sidebar' },
  );
  const about = sdk.defineOffer(tools, { label: 'About' });

  it('asks for nothing where it says nothing, and says its size and what its heading opens', () => {
    const limits = sdk.defineOffer(sdk.hostPoints.resourcePanel, {
      label: 'Limits',
      size: 'small',
      when: { type: pools },
    });
    const fleet = sdk.defineOffer(sdk.hostPoints.connectionPanel, {
      label: 'Karpenter',
      size: 'medium',
      when: { serves: pools },
      opens: 'about',
    });
    expect([limits.requests, limits.size, fleet.opens]).toEqual([[], 'small', 'about']);
    sdk.definePlugin({ id: 'karpenter', offers: { limits, fleet, about } });
    const tab = sdk.defineOffer(sdk.hostPoints.resourceTab, {
      label: 'Pools',
      when: { type: pools },
    });
    sdk.definePlugin({
      id: 'karpenter',
      offers: {
        tab,
        opener: sdk.defineOffer(sdk.hostPoints.resourcePanel, {
          label: 'Limits',
          size: 'small',
          when: { type: pools },
          opens: 'tab',
        }),
      },
    });
    sdk.definePlugin({
      id: 'karpenter',
      offers: {
        tab,
        // @ts-expect-error -- a panel of a connection has no page to switch a tab of
        opener: sdk.defineOffer(sdk.hostPoints.connectionPanel, {
          label: 'K',
          size: 'small',
          when: { serves: pools },
          opens: 'tab',
        }),
      },
    });
    // @ts-expect-error -- a panel says its size
    sdk.defineOffer(sdk.hostPoints.resourcePanel, { label: 'Limits', when: { type: pools } });
    sdk.defineOffer(sdk.hostPoints.resourcePanel, {
      label: 'Limits',
      size: 'small',
      // @ts-expect-error -- a panel of a resource names the types of its pages
      when: { serves: pools },
    });
    // @ts-expect-error -- a tab has no size
    sdk.defineOffer(sdk.hostPoints.resourceTab, { label: 'Tab', size: 'small' });
    // @ts-expect-error -- a panel of a connection says which connections
    sdk.defineOffer(sdk.hostPoints.connectionPanel, { label: 'K', size: 'small' });
    sdk.definePlugin({
      id: 'karpenter',
      offers: {
        // @ts-expect-error -- a panel opens a view of the plugin's own, and this is none
        fleet: sdk.defineOffer(sdk.hostPoints.connectionPanel, {
          label: 'K',
          size: 'small',
          when: { serves: pools },
          opens: 'nothing',
        }),
      },
    });
  });
});
