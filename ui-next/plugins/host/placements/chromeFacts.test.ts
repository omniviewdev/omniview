import { PLACEMENTS, PLACEMENTS_BY_KIND } from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it, vi } from 'vitest';
import {
  createTabsStore,
  NO_CONTEXT,
  normaliseContext,
  type TabContext,
} from '../../../shell/core/tabs';
import { chromeFacts, createChromeFacts, NO_FACTS } from './chromeFacts';

const context = (input: unknown): TabContext => normaliseContext(input) ?? NO_CONTEXT;
const FULL = context({
  plugin: { id: 'acme', name: 'Acme', icon: { glyph: 'cloud' } },
  connection: { id: 'prod-key', name: 'Production', visual: 'conn:acme/prod-key' },
  resource: { kind: 'Widget', name: 'blue' },
  resourceType: 'type:acme/widgets',
  resourceKey: 'acme/widgets/blue',
});

describe('the facts of a chrome point', () => {
  it.each(PLACEMENTS_BY_KIND.item)(
    'are the facts the catalogue gives %s, each as the type it names, and no other',
    (placement) => {
      const listed = PLACEMENTS[placement].facts;
      const facts = chromeFacts(FULL);
      for (const [name, tag] of Object.entries(listed)) {
        expect(typeof (facts as Readonly<Record<string, unknown>>)[name], name).toBe(tag);
      }

      // What the function builds is what some item placement lists: a source of a fact the catalogue does not give is a member nobody asked for.
      const everyListed = new Set(
        PLACEMENTS_BY_KIND.item.flatMap((entry) => Object.keys(PLACEMENTS[entry].facts)),
      );
      expect(Object.keys(facts).sort()).toEqual([...everyListed].sort());
    },
  );

  it("are the plugin's id, the plugin's own key for the connection, and the keys of the type and of the resource as the tab holds them", () => {
    expect(chromeFacts(FULL)).toStrictEqual({
      plugin: 'acme',
      connection: 'prod-key',
      resourceType: 'type:acme/widgets',
      resourceKey: 'acme/widgets/blue',
    });
  });

  it('have only the members that exist, never an empty one, and are frozen', () => {
    expect(chromeFacts(NO_CONTEXT)).toStrictEqual({});
    const partial = chromeFacts(context({ plugin: { id: 'acme', name: 'Acme' } }));
    expect(partial).toStrictEqual({ plugin: 'acme' });
    expect(Object.keys(partial)).toEqual(['plugin']);
    expect(Object.isFrozen(partial)).toBe(true);
    expect(Object.isFrozen(NO_FACTS)).toBe(true);
  });

  it("stay the same object while they are the same, whatever else the tab says: a name, an icon or the resource's words are no fact", () => {
    const before = chromeFacts(FULL);
    const renamed = context({
      plugin: { id: 'acme', name: 'Acme Cloud', icon: { glyph: 'server', tone: 'blue' } },
      connection: { id: 'prod-key', name: 'Prod', visual: 'conn:acme/prod-key' },
      resource: { kind: 'Gadget', name: 'red' },
      resourceType: 'type:acme/widgets',
      resourceKey: 'acme/widgets/blue',
    });
    expect(chromeFacts(renamed, before)).toBe(before);
    expect(
      chromeFacts(context({ ...FULL, connection: { id: 'dev-key', name: 'Production' } }), before),
    ).not.toBe(before);
    expect(chromeFacts(NO_CONTEXT, before)).toStrictEqual({});
    expect(chromeFacts(NO_CONTEXT, NO_FACTS)).toBe(NO_FACTS);
  });
});

describe('the facts of the tab on screen', () => {
  const contexts: Readonly<Record<string, TabContext>> = {
    first: FULL,
    // Another tab, the same facts, other words.
    second: context({
      plugin: { id: 'acme', name: 'Acme again' },
      connection: { id: 'prod-key', name: 'Prod' },
      resourceType: 'type:acme/widgets',
      resourceKey: 'acme/widgets/blue',
    }),
    third: context({
      plugin: { id: 'acme', name: 'Acme' },
      connection: { id: 'dev-key', name: 'Development' },
    }),
    bare: NO_CONTEXT,
  };
  const world = () => {
    const tabs = createTabsStore({
      contributions: {
        describe: (route) => ({ title: route.contribution, context: contexts[route.contribution] }),
      },
    });
    const store = createChromeFacts(tabs);
    const open = (name: string) =>
      tabs.open({ route: { plugin: 'acme', contribution: name } }, { how: 'new' });
    return { tabs, store, open };
  };

  it('are none while there is no tab, those of the tab on screen after, and the same object for another tab that says the same', () => {
    const { tabs, store, open } = world();
    expect(store.getSnapshot()).toBe(NO_FACTS);
    open('first');
    const first = store.getSnapshot();
    expect(first).toStrictEqual({
      plugin: 'acme',
      connection: 'prod-key',
      resourceType: 'type:acme/widgets',
      resourceKey: 'acme/widgets/blue',
    });
    expect(store.getSnapshot()).toBe(first);
    open('second');
    expect(store.getSnapshot()).toBe(first);
    open('third');
    expect(store.getSnapshot()).toStrictEqual({ plugin: 'acme', connection: 'dev-key' });
    open('bare');
    expect(store.getSnapshot()).toBe(NO_FACTS);
    const ids = tabs.selectors.ids(tabs.getSnapshot());
    tabs.activate(ids[0]);
    expect(store.getSnapshot()).toStrictEqual(first);
  });

  it('tell a listener when the tab on screen changes, and stop telling it when it is let go', () => {
    const { store, open } = world();
    const told = vi.fn();
    const stop = store.subscribe(told);
    open('first');
    expect(told).toHaveBeenCalledTimes(1);
    open('third');
    expect(told).toHaveBeenCalledTimes(2);
    stop();
    open('bare');
    expect(told).toHaveBeenCalledTimes(2);
  });
});
