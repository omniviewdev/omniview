import type { LinkedResource, PageLinkTarget } from '@omniviewdev/kit';
import type { ContributionV1, DetailPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { describe, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../../shell';
import { acme } from '../../testing';
import type { PluginEntry } from '../../loader/pluginStore';
import { createResourceLinks } from './resources';
import { parseRoute } from './route';

// How the window finds the page that shows a resource and opens it, over invented plugins: the page is the one the plugin's own mapping of an address names, from the contributions the window has admitted, bound to the connection the resource is in.

const GADGET_PAGE: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/gadgets',
  definition: {
    kind: 'Gadget',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: () => ({
    scope: [],
    source: {
      state: { kind: 'ready' },
      view: undefined,
      refreshing: false,
      refresh: async () => undefined,
    },
  }),
};

/** A plugin whose mapping gives a page for a gadget, a list page for a sprocket and none for anything else. */
const contributionOf = (
  resourceTarget: NonNullable<ContributionV1['palette']>['resourceTarget'] = ({ type, id }) =>
    type === 'gadgets'
      ? { page: 'gadget', params: { name: id } }
      : type === 'sprockets'
        ? { page: 'widgets' }
        : undefined,
) => acme({ pages: { ...acme().pages, gadget: GADGET_PAGE }, palette: { resourceTarget } });

const ready = (id: string, contribution = contributionOf()): PluginEntry => ({
  id,
  name: `${id} plugin`,
  phase: 'ready',
  contribution,
});

const sourceOf = (...entries: readonly PluginEntry[]) => ({
  getSnapshot: () => entries,
  subscribe: () => () => undefined,
});

const resource = (
  plugin: string,
  type: string,
  id: string,
  connection = 'north',
): LinkedResource => ({
  plugin,
  connection,
  reference: {
    address: { provider: 'acme', type, scope: [{ dimension: 'bay', value: 'east' }], id },
  },
});

function openerOf(entries: readonly PluginEntry[], platform: 'mac' | 'other' = 'other') {
  const open = vi.fn();
  const tabs = { open } as unknown as TabsStore;
  return { open, links: createResourceLinks({ tabs, plugins: sourceOf(...entries), platform }) };
}

const CLICK = {
  type: 'click',
  button: 0,
  metaKey: false,
  ctrlKey: false,
  shiftKey: false,
  altKey: false,
};

describe('the address of the page that shows a resource', () => {
  it('is the page of the plugin the resource names, in the connection the resource is in, and reads back as the route it opens', () => {
    const { links } = openerOf([ready('acme'), ready('other')]);

    const href = links.hrefOf(resource('other', 'gadgets', 'g'));
    expect(href).toBe('#/other/gadget?name=g&connection=north');
    expect(parseRoute(href ?? '')).toEqual({
      plugin: 'other',
      page: 'gadget',
      connection: 'north',
      params: { name: 'g' },
    });
  });

  it('is none for a plugin that is not loaded, one that is not there, and a page that does not show a resource', () => {
    const loading: PluginEntry = { id: 'slow', name: 'Slow', phase: 'loading' };
    const { links } = openerOf([ready('acme'), loading]);

    expect(links.hrefOf(resource('slow', 'gadgets', 'g'))).toBeUndefined();
    expect(links.hrefOf(resource('absent', 'gadgets', 'g'))).toBeUndefined();
    expect(links.hrefOf(resource('acme', 'sprockets', 's'))).toBeUndefined();
  });

  it("is the host's page of the object, in the owner's plugin, for a kind that the plugin maps to no page and no detail page claims", () => {
    const { links } = openerOf([ready('acme'), ready('unmapped', acme())]);

    expect(links.hrefOf(resource('acme', 'gizmos', 'g'))).toBe(
      '#/acme/omniview.schema-object?type=gizmos&id=g&scope.bay=%3Deast&connection=north',
    );
    expect(links.hrefOf(resource('unmapped', 'gadgets', 'g'))).toBe(
      '#/unmapped/omniview.schema-object?type=gadgets&id=g&scope.bay=%3Deast&connection=north',
    );
  });

  it("keeps every dimension of the object's identity through the address, one with an empty value among them", () => {
    const { links } = openerOf([ready('acme')]);
    const base = resource('acme', 'gizmos', 'g');
    const scoped: LinkedResource = {
      ...base,
      reference: {
        address: {
          ...base.reference.address,
          scope: [
            { dimension: 'bay', value: '' },
            { dimension: 'type', value: '=x' },
          ],
        },
      },
    };

    expect(parseRoute(links.hrefOf(scoped) ?? '')).toEqual({
      plugin: 'acme',
      page: 'omniview.schema-object',
      connection: 'north',
      params: { type: 'gizmos', id: 'g', 'scope.bay': '=', 'scope.type': '==x' },
    });
  });

  it.each([
    [
      'names a dimension twice',
      [
        { dimension: 'bay', value: 'east' },
        { dimension: 'bay', value: 'west' },
      ],
    ],
    ['names a dimension with no name', [{ dimension: '', value: 'east' }]],
    ['holds a value that is not text', [{ dimension: 'bay', value: 7 }]],
    ['holds an entry that is not an object', ['bay']],
  ])('is none for an identity whose scope %s', (_case, scope) => {
    const { links } = openerOf([ready('acme')]);
    const base = resource('acme', 'gizmos', 'g');
    // A link is plugin data: its type says more than it holds to.
    const malformed: unknown = {
      ...base,
      reference: { address: { ...base.reference.address, scope } },
    };

    expect(links.hrefOf(malformed as LinkedResource)).toBeUndefined();
  });

  it('is none for a kind that a detail page of the plugin claims and its mapping gives no page for', () => {
    const { links } = openerOf([
      ready(
        'acme',
        contributionOf(() => undefined),
      ),
    ]);

    expect(links.hrefOf(resource('acme', 'gadgets', 'g'))).toBeUndefined();
  });

  it('is not taken from a detail page of another plugin, or of the same type of another provider', () => {
    const { links } = openerOf([ready('acme'), ready('unmapped', acme())]);
    const elsewhere = resource('acme', 'gadgets', 'g');
    const foreign: LinkedResource = {
      ...elsewhere,
      reference: { address: { ...elsewhere.reference.address, provider: 'other' } },
    };

    // acme claims gadgets of acme: the plugin beside it does not, and acme claims no gadgets of another provider.
    expect(links.hrefOf(resource('unmapped', 'gadgets', 'g'))).toContain('omniview.schema-object');
    expect(
      openerOf([
        ready(
          'acme',
          contributionOf(() => undefined),
        ),
      ]).links.hrefOf(foreign),
    ).toContain('omniview.schema-object');
  });

  it("is none when the plugin's mapping throws, or names a page of another shape than a page of its own", () => {
    // A mapping is plugin code: whatever it answers is data, and a target that names a resource instead of a page is refused.
    const crossing: unknown = { resource: resource('acme', 'gadgets', 'g') };
    const { links } = openerOf([
      ready(
        'throws',
        contributionOf(() => {
          throw new Error('boom');
        }),
      ),
      ready(
        'misspelled',
        contributionOf(() => ({ page: 'missing' })),
      ),
      ready(
        'crossing',
        contributionOf(() => crossing as PageLinkTarget),
      ),
    ]);

    for (const plugin of ['throws', 'misspelled', 'crossing']) {
      expect(links.hrefOf(resource(plugin, 'gadgets', 'g')), plugin).toBeUndefined();
    }
  });

  it("asks the plugin's mapping for the address as the palette does, with no authority and no connection, and for the resource's own connection to bind the page", () => {
    const mapping = vi.fn<NonNullable<NonNullable<ContributionV1['palette']>['resourceTarget']>>(
      ({ id }) => ({ page: 'gadget', params: { name: id } }),
    );
    const { links } = openerOf([ready('acme', contributionOf(mapping))]);

    expect(links.hrefOf(resource('acme', 'gadgets', 'g', 'south'))).toBe(
      '#/acme/gadget?name=g&connection=south',
    );
    expect(mapping).toHaveBeenCalledWith({
      provider: 'acme',
      type: 'gadgets',
      id: 'g',
      scope: [{ dimension: 'bay', value: 'east' }],
    });
  });
});

describe('opening a resource', () => {
  it("opens the page in the tab the person's activation chooses, as a link to a page does: a plain click is smart, Command (a Mac) or Control (elsewhere) opens in the background, with Shift a new tab", () => {
    const mac = openerOf([ready('acme')], 'mac');
    const other = openerOf([ready('acme')]);
    const gadget = resource('acme', 'gadgets', 'g');

    mac.links.onOpen(gadget, CLICK);
    mac.links.onOpen(gadget, { ...CLICK, metaKey: true });
    mac.links.onOpen(gadget, { ...CLICK, metaKey: true, shiftKey: true });
    other.links.onOpen(gadget, { ...CLICK, ctrlKey: true });
    other.links.onOpen(gadget, { ...CLICK, type: 'auxclick', button: 1 });

    const route = {
      plugin: 'acme',
      contribution: 'gadget',
      params: { name: 'g', connection: 'north' },
    };
    expect(mac.open.mock.calls).toEqual([
      [{ route }, { how: 'smart', source: 'link' }],
      [{ route }, { how: 'background', source: 'link' }],
      [{ route }, { how: 'new', source: 'link' }],
    ]);
    expect(other.open.mock.calls.map(([, options]) => options)).toEqual([
      { how: 'background', source: 'link' },
      { how: 'background', source: 'link' },
    ]);
  });

  it('opens a plain open for code that has no activation, and answers that it opened', () => {
    const { links, open } = openerOf([ready('acme')]);

    expect(links.open(resource('acme', 'gadgets', 'g'), undefined)).toBe('opened');
    expect(open).toHaveBeenCalledWith(
      {
        route: {
          plugin: 'acme',
          contribution: 'gadget',
          params: { name: 'g', connection: 'north' },
        },
      },
      { how: 'smart', source: 'link' },
    );
  });

  it('opens nothing and says so when no page shows the resource', () => {
    const { links, open } = openerOf([ready('acme')]);

    expect(links.open(resource('acme', 'sprockets', 's'), undefined)).toBe('unavailable');
    expect(links.open(resource('absent', 'gadgets', 'g'), CLICK)).toBe('unavailable');
    expect(open).not.toHaveBeenCalled();
  });

  it('finds the page from the plugins the window has when it is asked, not from the ones it had when the opener was made', () => {
    let entries: readonly PluginEntry[] = [];
    const open = vi.fn();
    const links = createResourceLinks({
      tabs: { open } as unknown as TabsStore,
      plugins: { getSnapshot: () => entries, subscribe: () => () => undefined },
      platform: 'other',
    });
    const gadget = resource('acme', 'gadgets', 'g');

    expect(links.open(gadget, undefined)).toBe('unavailable');
    entries = [ready('acme')];
    expect(links.open(gadget, undefined)).toBe('opened');
  });
});
