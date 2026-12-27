import { describe, expect, it, vi } from 'vitest';
import type { ExtensionEdge, ExtensionManifest, ExtensionOffer, ExtensionPoint } from '@omniviewdev/runtime/internal/extensions-v2';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import { backendActionActs, type ExtensionActionHost } from './extensionMenu';

// What a menu item that fills a parameter needs is a chunk of its own: only a source with such an item asks for it, and its other items do not wait.
const chunk = vi.hoisted(() => {
  const held = { asked: 0, arrive: () => undefined as void, arrived: undefined as unknown as Promise<void> };
  held.arrived = new Promise<void>((resolve) => {
    held.arrive = resolve;
  });
  return held;
});
vi.mock('./actions/filled', async (original) => {
  chunk.asked += 1;
  await chunk.arrived;
  return original();
});

const menu = { protocol: 'owner/item@1', kind: 'menu', fields: { tag: 'string' } } as const;
const actions = { ...menu, id: 'actions', label: 'Actions', placement: 'context-menu', contract: { package: '@unit/points', version: '1.0.0', export: 'actions' } } as const satisfies ExtensionPoint;
const read = { ...menu, id: 'read', label: 'Read', requests: [], action: { kind: 'action', id: 'read' } } as const satisfies ExtensionOffer;
const mark = { ...menu, id: 'mark', label: 'Mark', requests: [], action: { kind: 'action', id: 'mark', fill: { node: 'id' } } } as const satisfies ExtensionOffer;

function source(id: string, points: readonly ExtensionPoint[], offers: readonly ExtensionOffer[]): ExtensionSource {
  const bindings: readonly ExtensionEdge[] = offers.map(offer => ({ offer: offer.id, target: 'owner/actions' }));
  return { id, generation: 'one', ordinaryReady: points.length > 0, manifest: JSON.stringify({ schemaVersion: 2, id, points, offers, bindings } satisfies ExtensionManifest) };
}

describe('the chunk of a menu item that fills a parameter', () => {
  it('is not asked for by a source with no such item, and holds back nothing of one that has', async () => {
    const owner = source('owner', [actions], []);
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, source('plain', [], [read])]);
    await vi.dynamicImportSettled();
    expect(chunk.asked).toBe(0);
    authority.dispose();

    const filling = new ExtensionAuthority();
    await filling.replaceSources([owner, source('peer', [], [read, mark])]);
    const bindings = filling.point('owner/actions');
    expect(bindings.map(binding => binding.offer)).toEqual(['peer/mark', 'peer/read']);
    const filled = () => filling.backendActionOf(bindings[0])?.filler;
    expect(filled()).toBeUndefined();

    // A menu hears that the item can now be offered.
    const heard = vi.fn();
    const host = { store: { subscribe: () => () => undefined }, runner: {} } as unknown as ExtensionActionHost;
    const stop = backendActionActs(filling, host, { current: () => true, watch: () => () => undefined }).subscribe(heard);
    chunk.arrive();
    await vi.waitFor(() => {
      expect(heard).toHaveBeenCalled();
    });
    expect(filled()).toBeTypeOf('function');
    expect(chunk.asked).toBe(1);
    stop();
    filling.dispose();
  });
});
