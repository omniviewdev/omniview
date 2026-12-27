// @vitest-environment node
import path from 'node:path';
import ts from 'typescript';
import { describe, expect, it } from 'vitest';
import * as sdk from './v2.js';

describe('@omniviewdev/runtime/ui/extensions/v2', () => {
  it('exports only literal author builders, the points of the host and the outlet presenters', () => {
    expect(Object.keys(sdk).sort()).toEqual([
      'defineCellOffer', 'defineItemOffer', 'defineMenuOffer', 'defineOffer', 'definePlugin', 'definePoint', 'defineProtocol', 'defineViewOffer',
      'hostPoints', 'menuOutlet', 'outlet', 'tabOutlet', 'types',
    ]);
  });

  it('declares one reference for each point of the host, with the protocol the catalogue publishes for it', () => {
    const fields = { plugin: 'string', connection: 'string', resourceType: 'string', resourceKey: 'string', provider: 'string', type: 'string', id: 'string', name: 'string', scope: 'list', version: 'string' };
    const resource = (name: string, label: string, kind: string) => ({
      owner: 'host', id: name, label, placement: name,
      protocol: { id: `host/${name}@1`, published: true, kind, fields, optional: Object.keys(fields).slice(2) },
    });
    expect(sdk.hostPoints).toEqual({
      resourceTab: resource('resource-tab', 'Resource tab', 'view'),
      resourceItem: resource('resource-item', 'Resource item', 'menu'),
      resourceSection: resource('resource-section', 'Resource section', 'section'),
      resourcePanel: resource('resource-panel', 'Resource panel', 'view'),
      connectionPanel: {
        owner: 'host', id: 'connection-panel', label: 'Connection panel', placement: 'connection-panel',
        protocol: { id: 'host/connection-panel@1', published: true, kind: 'view', fields: { plugin: 'string', connection: 'string' }, optional: [] },
      },
      statusBar: {
        owner: 'host', id: 'status-bar', label: 'Status bar', placement: 'status-bar',
        protocol: { id: 'host/status-item@1', published: true, kind: 'item', fields: { plugin: 'string', connection: 'string', resourceType: 'string', resourceKey: 'string' }, optional: ['plugin', 'connection', 'resourceType', 'resourceKey'] },
      },
      topBar: {
        owner: 'host', id: 'top-bar', label: 'Top bar', placement: 'top-bar',
        protocol: { id: 'host/top-item@1', published: true, kind: 'item', fields: { plugin: 'string', connection: 'string', resourceType: 'string', resourceKey: 'string' }, optional: ['plugin', 'connection', 'resourceType', 'resourceKey'] },
      },
      listColumn: { owner: 'host', id: 'list-column', label: 'List column', placement: 'list-column', protocol: { id: 'host/column@1', published: true, kind: 'cell', fields: {}, optional: [] } },
    });
    for (const point of Object.values(sdk.hostPoints)) {
      expect([point, point.protocol, point.protocol.fields, point.protocol.optional].every(Object.isFrozen)).toBe(true);
    }
  });

  it('has no type for a column of two sources, of two tests of the type, of five tests or of a value the backend reads', () => {
    const type = { type: { provider: 'acme', type: 'widgets:/cogs' } } as const;
    const serves = { serves: { provider: 'acme', type: 'widgets:acme.io/*' } } as const;
    const refused = () => [
      // @ts-expect-error a value has one source
      sdk.defineCellOffer(sdk.hostPoints.listColumn, { label: 'Pool', value: { label: 'tier', linked: { kind: 'pools' } }, when: [type] }),
      // @ts-expect-error the type is tested once
      sdk.defineCellOffer(sdk.hostPoints.listColumn, { label: 'Pool', value: { label: 'tier' }, when: [type, type] }),
      // @ts-expect-error at most four tests
      sdk.defineCellOffer(sdk.hostPoints.listColumn, { label: 'Pool', value: { label: 'tier' }, when: [type, serves, serves, serves, serves] }),
      // @ts-expect-error no read of the backend is offered
      sdk.defineCellOffer(sdk.hostPoints.listColumn, { label: 'Pool', value: { read: 'claims', member: 'age' }, when: [type] }),
    ];
    expect(refused).toBeTypeOf('function');
  });

  it('binds a column to its host point alone, and asks it for no fact', () => {
    const when = [{ type: { provider: 'acme', type: 'widgets:/cogs' } }] as const;
    const column = sdk.defineCellOffer(sdk.hostPoints.listColumn, { label: 'Pool', value: { label: 'acme.io/pool' }, width: 'wide', when });
    expect(column).toEqual({ protocol: sdk.hostPoints.listColumn.protocol, targets: [{ point: sdk.hostPoints.listColumn, when }], label: 'Pool', value: { label: 'acme.io/pool' }, width: 'wide', requests: [] });
  });

  it('binds an item offer to its host point alone, with the condition on that one binding and the rest of its options as written', () => {
    const when = [{ field: 'plugin', equals: 'aws' }] as const;
    const narrowed = sdk.defineItemOffer(sdk.hostPoints.statusBar, { label: 'Cost', requests: ['plugin'], when, order: 10, action: { kind: 'info' } });
    expect(narrowed).toEqual({
      protocol: sdk.hostPoints.statusBar.protocol, targets: [{ point: sdk.hostPoints.statusBar, when }], label: 'Cost', requests: ['plugin'], order: 10, action: { kind: 'info' },
    });
    expect(Object.keys(narrowed)).not.toContain('when');
    expect(sdk.defineItemOffer(sdk.hostPoints.topBar, { label: 'Alerts', requests: [] })).toEqual({
      protocol: sdk.hostPoints.topBar.protocol, targets: [sdk.hostPoints.topBar], label: 'Alerts', requests: [],
    });
  });

  it('preserves protocol, point, offer and descriptor data without registering anything', () => {
    const protocol = sdk.defineProtocol('owner/inspector@1', { kind: 'view', fields: { count: 'number' }, optional: ['count'] });
    expect(protocol).toEqual({ id: 'owner/inspector@1', published: false, kind: 'view', fields: { count: 'number' }, optional: ['count'] });
    const point = sdk.definePoint('owner', 'inspectors', protocol, { label: 'Inspectors', placement: 'detail-tab' });
    expect(point).toEqual({ owner: 'owner', id: 'inspectors', protocol, label: 'Inspectors', placement: 'detail-tab' });
    const options = { label: 'Edges', requests: ['count'], targets: [{ point, when: [{ field: 'count', equals: 0 }, { linked: 'edges' }] }], linked: { kinds: ['edges'] } } as const;
    const edges = sdk.defineViewOffer(protocol, options);
    expect(edges).toEqual({ protocol, ...options });
    expect(edges.targets).toBe(options.targets);
    const descriptor = { id: 'peer', offers: { edges } } as const;
    expect(sdk.definePlugin(descriptor)).toBe(descriptor);
  });

  it('returns only the local point ID and the supplied owner context; does not walk or load data', () => {
    const context = Object.defineProperty({ kind: 'Resource' }, 'count', { get: () => { throw new Error('unexpected projection'); } });
    const fields = { kind: 'string', count: 'number' } as const;
    const tabs = sdk.definePoint('owner', 'tabs', sdk.defineProtocol('owner/tab@1', { kind: 'view', fields, optional: ['count'] }), {
      label: 'Tabs', placement: 'detail-tab',
    });
    const actions = sdk.definePoint('owner', 'actions', sdk.defineProtocol('owner/menu@1', { kind: 'menu', fields, optional: ['count'] }), {
      label: 'Actions', placement: 'context-menu',
    });
    const section = sdk.definePoint('owner', 'usage', sdk.defineProtocol('owner/usage@1', { kind: 'section', fields: { used: 'number', capacity: 'number' }, schema: { label: 'string', value: 'string' } }), {
      label: 'Usage', placement: 'overview-section',
    });
    const usage = { used: 0, capacity: 1 };
    expect(sdk.outlet(section, usage)).toEqual({ point: 'usage', context: usage });
    for (const [placed, id] of [[sdk.tabOutlet(tabs, context), 'tabs'], [sdk.menuOutlet(actions, context), 'actions']] as const) {
      expect(Object.keys(placed).sort()).toEqual(['context', 'point']);
      expect(placed.point).toBe(id);
      expect(placed.context).toBe(context);
    }
  });

  it('checks author projections and negative declarations with strict optional properties and no ambient UI or Node types', () => {
    const fixture = path.resolve(import.meta.dirname, '../../../scripts/fixtures/extensions-v2-author.ts');
    const program = ts.createProgram([fixture], {
      target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.ESNext, moduleResolution: ts.ModuleResolutionKind.Bundler,
      strict: true, exactOptionalPropertyTypes: true, noEmit: true, types: [], lib: ['lib.es2020.d.ts'],
    });
    const diagnostics = ts.formatDiagnostics(ts.getPreEmitDiagnostics(program), {
      getCanonicalFileName: (name) => name, getCurrentDirectory: ts.sys.getCurrentDirectory, getNewLine: () => '\n',
    });
    expect(diagnostics).toBe('');
    // The compiler reads the whole library here. The limit is for a hang: how fast the machine is does not decide the result.
  }, 120_000);
});

describe('the offers of a panel', () => {
  const pools = sdk.types({ provider: 'kubernetes', type: 'k8s:karpenter.sh/nodepools' });
  const tools = sdk.definePoint('kubernetes', 'tools', sdk.defineProtocol('kubernetes/tools@1', { kind: 'view', fields: {} }), { label: 'Tools', placement: 'sidebar' });
  const about = sdk.defineViewOffer(tools.protocol, { label: 'About', requests: [], targets: [tools] });

  it('asks for nothing where it says nothing, and says its size and what its heading opens', () => {
    const limits = sdk.defineViewOffer(sdk.hostPoints.resourcePanel, { label: 'Limits', size: 'small', when: [{ type: pools }] });
    const fleet = sdk.defineViewOffer(sdk.hostPoints.connectionPanel, { label: 'Karpenter', size: 'medium', when: [{ serves: pools }], opens: 'about' });
    expect([limits.requests, limits.size, fleet.opens]).toEqual([[], 'small', 'about']);
    sdk.definePlugin({ id: 'karpenter', offers: { limits, fleet, about } });
    const tab = sdk.defineViewOffer(sdk.hostPoints.resourceTab, { label: 'Pools', requests: [], when: [{ type: pools }] });
    sdk.definePlugin({ id: 'karpenter', offers: { tab, opener: sdk.defineViewOffer(sdk.hostPoints.resourcePanel, { label: 'Limits', size: 'small', when: [{ type: pools }], opens: 'tab' }) } });
    // @ts-expect-error -- a panel of a connection has no page to switch a tab of
    sdk.definePlugin({ id: 'karpenter', offers: { tab, opener: sdk.defineViewOffer(sdk.hostPoints.connectionPanel, { label: 'K', size: 'small', when: [{ serves: pools }], opens: 'tab' }) } });
    // @ts-expect-error -- a panel says its size
    sdk.defineViewOffer(sdk.hostPoints.resourcePanel, { label: 'Limits', when: [{ type: pools }] });
    // @ts-expect-error -- a panel of a resource names the types of its pages
    sdk.defineViewOffer(sdk.hostPoints.resourcePanel, { label: 'Limits', size: 'small' });
    // @ts-expect-error -- and they are tested first
    sdk.defineViewOffer(sdk.hostPoints.resourcePanel, { label: 'Limits', size: 'small', when: [{ serves: pools }] });
    // @ts-expect-error -- a tab has no size
    sdk.defineViewOffer(sdk.hostPoints.resourceTab, { label: 'Tab', requests: [], size: 'small' });
    // @ts-expect-error -- a panel of a connection says which connections
    sdk.defineViewOffer(sdk.hostPoints.connectionPanel, { label: 'K', size: 'small' });
    // @ts-expect-error -- a panel opens a view of the plugin's own, and this is none
    sdk.definePlugin({ id: 'karpenter', offers: { fleet: sdk.defineViewOffer(sdk.hostPoints.connectionPanel, { label: 'K', size: 'small', when: [{ serves: pools }], opens: 'nothing' }) } });
  });
});
