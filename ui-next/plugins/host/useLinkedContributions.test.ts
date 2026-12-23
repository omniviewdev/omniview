import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type { ExtensionManifest, ExtensionOffer, ExtensionPoint } from '@omniviewdev/runtime/internal/extensions-v2';
import type { GraphLinked } from '@omniviewdev/runtime/models';
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { neighbourhood, node } from '../../graph/testing';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import { createBindingDouble, createPortDouble, link, REQUEST } from './relationships/testing';
import { useLinkedContributions, type LinkedSource } from './useLinkedContributions';

// Who reads what a page's subject is linked to: one read of the host for each contributor, over the page's one watch of its neighbourhood.

const hub = vi.hoisted(() => ({ use: undefined as unknown as (binding: unknown) => unknown }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeApi>()),
  useGraphBinding: (binding: unknown) => hub.use(binding),
}));

afterEach(() => {
  cleanup();
});

const point = 'owner/tabs';
const tabs = {
  id: 'tabs', kind: 'view', protocol: 'owner/item@1', fields: { kind: 'string' }, placement: 'detail-tab', label: 'Detail', contract: { package: '@unit/points', version: '1.0.0', export: 'tabs' },
} as const satisfies ExtensionPoint;
const offer = (id: string, linked: Record<string, unknown>) => ({ id, label: id, kind: 'view', protocol: 'owner/item@1', fields: { kind: 'string' }, requests: ['kind'], linked }) as unknown as ExtensionOffer;

function source(id: string, points: readonly ExtensionPoint[], offers: readonly ExtensionOffer[]): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings: offers.map(one => ({ offer: one.id, target: point })) };
  return { id, generation: 'one', manifest: JSON.stringify(manifest), ordinaryReady: points.length > 0 };
}

const answer: GraphLinked = { roots: [{ found: true, count: { n: 0, atLeast: false }, nodes: [], edges: [] }], coverage: { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '', beforeHistoryStart: false, skipped: [] }, truncation: { truncated: false, causes: [] } };
const coded = (code: string) => new Error(JSON.stringify({ type: 'omniview:resource/forbidden', title: 'Forbidden', status: 403, detail: 'Not this window.', code }));

// oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
async function page(read: LinkedSource['read'] = () => Object.assign(Promise.resolve(answer), { cancel: () => undefined })) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([
    source('owner', [tabs], []),
    source('peer', [], [offer('groups', { kinds: ['groups'] }), offer('certificates', { kinds: ['certificates'], includeWeak: true })]),
    source('other', [], [offer('volumes', { kinds: ['volumes'] })]),
  ]);
  const visit = {};
  authority.setPlacement({}, { point, owner: 'owner', placement: 'detail-tab', ready: true, visible: true, subject: 'owner', connection: 'north', visit, scopeKey: 'first', context: { kind: 'item' } });
  const binding = createBindingDouble(neighbourhood([node('widgets', 'alpha', 0)]));
  hub.use = binding.use as (binding: unknown) => unknown;
  const asked: Array<readonly [string, unknown, unknown]> = [];
  const port = createPortDouble();
  const linked: LinkedSource = {
    port: async () => port.port,
    weakLinks: port.port.weakLinks,
    read: (contributor, subject, request) => {
      asked.push([contributor, subject, request]);
      return read(contributor, subject, request);
    },
    labelOf: (_plugin, connection) => connection,
  };
  const view = renderHook(() => {
    useLinkedContributions(authority, visit, REQUEST, linked);
  });
  await act(async () => undefined);
  await act(async () => undefined);
  return { authority, visit, binding, port, asked, view };
}

describe('the reads of what a subject is linked to', () => {
  it('asks each contributor once, for all its offers, of the subject the page binds', async () => {
    const { asked, port } = await page();
    const subject = { pluginID: 'acme', route: { connection: 'north' }, reference: REQUEST.reference };
    expect(asked).toEqual([
      ['other', subject, { types: ['volumes'], links: 'strong' }],
      ['peer', subject, { types: ['certificates', 'groups'], links: 'strong' }],
    ]);
    expect(port.bound).toHaveLength(1);
  });

  it('asks for weak links when an offer asks for them and the person turned them on', async () => {
    const { asked, port } = await page();
    asked.length = 0;
    await act(async () => {
      port.turnWeak(true);
    });
    await act(async () => undefined);
    expect(asked.map(([contributor, , request]) => [contributor, (request as { links: string }).links])).toEqual([['peer', 'all']]);
  });

  it('reads again when the page watch says the neighbourhood changed, and not otherwise', async () => {
    const { asked, binding } = await page();
    asked.length = 0;
    await act(async () => {
      binding.say(neighbourhood([node('widgets', 'alpha', 0)]));
    });
    expect(asked).toEqual([]);
    await act(async () => {
      binding.say(neighbourhood([node('widgets', 'alpha', 0), node('gadgets', 'g', 1)], [link(0, 1, 'uses')]));
    });
    expect(asked.map(([contributor]) => contributor)).toEqual(['other', 'peer']);
  });

  it('tells the authority what each read came to', async () => {
    // oxlint-disable-next-line typescript/promise-function-async -- as above
    const { authority, visit } = await page((contributor) => Object.assign(
      contributor === 'peer' ? Promise.resolve(answer) : Promise.reject<GraphLinked>(coded('FORBIDDEN')),
      { cancel: () => undefined },
    ));
    expect(authority.linkedAnswer(visit, 'peer/groups')).toMatchObject({ state: 'ready' });
    expect(authority.linkedAnswer(visit, 'other/volumes')).toEqual({ state: 'unavailable' });
  });
});
