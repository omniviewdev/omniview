import type { MenuItem } from '@omniviewdev/kit';
import { describe, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../../shell/core/tabs';
import { connection, connectionStore, hostConnections, saidOf } from '../home/homeTesting';
import { placeMenu, type PlaceOfMenu } from './menu';

const eu = connection('cloud', 'eu', 'eu');

function world(row = eu) {
  const host = hostConnections(connectionStore([row]));
  host.organization.say(saidOf([row]));
  const closeMany = vi.fn<TabsStore['closeMany']>();
  const disconnect = vi.fn(async () => Promise.resolve({ ok: true as const }));
  const menu = (over: Partial<PlaceOfMenu> = {}) =>
    placeMenu(
      { tabs: { closeMany }, connections: host, verbs: { disconnect }, appName: () => 'Cloud' },
      { connection: { plugin: 'cloud', key: 'eu' }, kept: false, tabs: ['t1', 't2'], ...over },
    ).filter((item): item is Extract<MenuItem, { kind: 'action' }> => item.kind === 'action');
  const choose = (label: string) => {
    menu()
      .find((item) => item.label === label)
      ?.onSelect();
  };
  return { host, closeMany, disconnect, menu, choose };
}

describe('the menu of a place', () => {
  it('opens, keeps, disconnects and closes that one connection', () => {
    const { host, closeMany, disconnect, choose } = world();
    choose('Open in new tab');
    choose('Keep in this row');
    choose('Disconnect');
    choose('Close its 2 tabs');
    expect(host.go).toHaveBeenCalledWith('cloud', 'eu', { how: 'new', source: 'places' });
    expect(host.cards.favourite).toHaveBeenCalledWith('cloud', 'eu', true);
    expect(disconnect).toHaveBeenCalledWith('cloud', 'eu');
    expect(closeMany).toHaveBeenCalledWith('area', 't1');
  });

  it('says who keeps the favorites where that is the app', () => {
    const { host, menu } = world();
    host.organization.say({ ...saidOf([eu]), keepers: ['cloud'] });
    expect(menu().find(({ id }) => id === 'keep')?.disabled).toBe(
      'Cloud keeps its favorites: mark it as one there',
    );
  });

  it('offers a login where it is refused, and no disconnect', () => {
    const labels = world(connection('cloud', 'eu', 'eu', 'unauthorized'))
      .menu()
      .map(({ label }) => label);
    expect(labels).toContain('Sign in');
    expect(labels).not.toContain('Disconnect');
  });

  it('only closes the tabs of a place that is no connection', () => {
    expect(
      world()
        .menu({ connection: undefined, tabs: ['t1'] })
        .map(({ label }) => label),
    ).toEqual(['Close its tab']);
  });
});
