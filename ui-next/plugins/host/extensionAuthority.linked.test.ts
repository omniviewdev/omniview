import type { ExtensionManifest, ExtensionOffer, ExtensionPoint } from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it } from 'vitest';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import type { LinkedAnswer } from './extensionLinked';

const point = 'owner/tabs';
const tabs = {
  id: 'tabs', kind: 'view', protocol: 'owner/item@1', fields: { kind: 'string' }, placement: 'detail-tab', label: 'Detail', contract: { package: '@unit/points', version: '1.0.0', export: 'tabs' },
} as const satisfies ExtensionPoint;
const related = { id: 'related', label: 'Related', kind: 'view', protocol: 'owner/item@1', fields: { kind: 'string' }, requests: ['kind'], linked: { kinds: ['groups'] } } as const satisfies ExtensionOffer;
const plain = { ...related, id: 'plain', label: 'Plain', linked: undefined } as const;

function source(id: string, points: readonly ExtensionPoint[], offers: readonly ExtensionOffer[], bindings: ExtensionManifest['bindings']): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings };
  return { id, generation: 'one', manifest: JSON.stringify(manifest), ordinaryReady: points.length > 0 };
}

const owner = source('owner', [tabs], [], []);
const peer = source('peer', [], [related, plain], [{ offer: 'related', target: point, when: [{ linked: 'volumes' }] }, { offer: 'plain', target: point }]);
const visit = {};
const ready = (rows: ReadonlyArray<{ readonly type: string }>): LinkedAnswer => ({
  state: 'ready', truncated: false, coverage: { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '', beforeHistoryStart: false, skipped: [] },
  rows: rows.map(({ type }) => ({ type, relationship: 'uses', sense: 'outgoing', plugin: 'peer', connectionLabel: 'north', name: 'a', displayName: 'a', handle: 'h', interval: { from: '', to: '' } })),
});

async function placed() {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([owner, peer]);
  const placement = authority.setPlacement({}, {
    point, owner: 'owner', placement: 'detail-tab', ready: true, visible: true, subject: 'owner', connection: 'west', visit, scopeKey: 'first', context: { kind: 'item' },
  })!;
  const offers = () => authority.eligible(placement).map(binding => binding.offer);
  return { authority, placement, offers };
}

describe('offers that read links', () => {
  it('wants one read of the kinds the contributor names, for the visit that is placed', async () => {
    const { authority } = await placed();
    expect(authority.linkedWants(visit)).toStrictEqual([{ contributor: 'peer', kinds: ['groups', 'volumes'], relationships: undefined, includeWeak: false }]);
    expect(authority.linkedWants({})).toEqual([]);
  });

  it('holds a condition on a link only once the read says the subject has one', async () => {
    const { authority, offers } = await placed();
    expect(offers()).toEqual(['peer/plain']);
    authority.setLinked(visit, 'peer', ready([{ type: 'volumes' }]));
    expect(offers()).toEqual(['peer/plain', 'peer/related']);
    authority.setLinked(visit, 'peer', ready([{ type: 'groups' }]));
    expect(offers(), 'the link of the condition is gone').toEqual(['peer/plain']);
  });

  it('retires a shown offer whose link is gone, and keeps one whose rows alone changed', async () => {
    const { authority, placement } = await placed();
    authority.setLinked(visit, 'peer', ready([{ type: 'volumes' }]));
    const binding = authority.eligible(placement).find(one => one.offer === 'peer/related')!;
    const demand = authority.beginDemand(placement, binding)!;
    expect(authority.linkedOf(demand)).toMatchObject({ state: 'ready' });
    authority.setLinked(visit, 'peer', ready([{ type: 'volumes' }, { type: 'groups' }]));
    expect(demand.signal.aborted).toBe(false);
    authority.setLinked(visit, 'peer', ready([]));
    expect(demand.signal.aborted).toBe(true);
  });
});
