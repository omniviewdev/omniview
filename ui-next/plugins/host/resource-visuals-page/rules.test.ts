import { describe, expect, it, vi } from 'vitest';
import { category, setting } from '../../../shell/settings/model/testing';
import type { HostCommit, HostSnapshot, SettingsChange } from '../../../shell/settings/model/types';
import {
  createVisualDocumentStore,
  documentOf,
  EMPTY_VISUAL_DOCUMENT,
  moved,
  storedRule,
  storedTexts,
  VISUAL_SETTING,
  withPack,
  withRules,
  withType,
  type VisualRule,
  type VisualSettingsClient,
} from './rules';

// The host refuses a commit of the visual rules unless its revision is the stored one plus one, and refuses any rule the commit makes invalid; it lets a stored rule that no longer validates through only when
// the commit carries its text unchanged (compared after JSON compaction, escapes and key order included). These tests hold the editor to that: a write is the next revision of what the host holds at the
// time, a rule the person did not touch is written back as it is stored, and a change names the rule the person saw, not a place in a list another window may have changed. Invented names (Acme, widgets).

const snapshotOf = (text: string): HostSnapshot => ({
  categories: {
    resourceVisuals: category('resourceVisuals', 'Resource Visuals', '', 'paintbrush', [
      setting('configuration', 'text', 'Resource visual rules', '', text),
    ]),
  },
});

function hostWith(initial: string) {
  let stored = initial;
  const commits: string[] = [];
  const told = new Set<(change: SettingsChange) => void>();
  const client: VisualSettingsClient = {
    snapshot: vi.fn(async () => snapshotOf(stored)),
    commit: vi.fn(async (_scope, values): Promise<HostCommit> => {
      const text = values[VISUAL_SETTING];
      if (typeof text !== 'string') {
        throw new Error('no document');
      }

      commits.push(text);
      stored = text;
      return { snapshot: snapshotOf(stored), applied: true, uncertain: false, message: '' };
    }),
    onChanged: (listener) => {
      told.add(listener);
      return () => {
        told.delete(listener);
      };
    },
  };
  return {
    client,
    commits,
    /** The host says that settings changed. */
    tell: (change: SettingsChange) => {
      for (const listener of [...told]) {
        listener(change);
      }
    },
    store: (text: string) => {
      stored = text;
    },
  };
}

const rule = (id: string, over: Partial<VisualRule> = {}): VisualRule => ({
  id,
  target: { provider: 'acme', type: 'acme:widgets' },
  style: { icon: 'rocket' },
  ...over,
});

// A rule the engine skips (its op is unknown), written the way the host's migration writes JSON: spaced, keys in its own order, `<` and `&` escaped.
const SKIPPED =
  '{ "id": "user/old", "target": {"type":"acme:widgets","provider":"acme"}, "when": [{"field":"name","op":"matches","value":"a\\u003cb\\u0026c, [d]"}], "style": {"icon":"box"} }';
const STORED = `{"version":2,"revision":4,"rules":[${SKIPPED},{"id":"user/a","target":{"provider":"acme","type":"acme:widgets"},"style":{"tone":"blue"},"order":1}],"packs":{"disabled":["acme/platform"]}}`;

describe('the store of the visual rules', () => {
  it('asks the host again for a commit that wrote to its category and for no other, and follows what it finds', async () => {
    const host = hostWith(STORED);
    const store = createVisualDocumentStore(host.client);
    const stop = store.subscribe(() => undefined);
    await vi.waitFor(() => {
      expect(store.getSnapshot().phase).toBe('ready');
    });
    const reads = vi.mocked(host.client.snapshot).mock.calls.length;
    host.store(STORED.replace('"revision":4', '"revision":5'));
    host.tell({ kind: 'host', categories: ['layout'] });
    host.tell({ kind: 'host', categories: [] });
    host.tell({ kind: 'plugin', pluginId: 'acme' });
    for (let turn = 0; turn < 10; turn += 1) {
      await Promise.resolve();
    }

    expect(vi.mocked(host.client.snapshot).mock.calls).toHaveLength(reads);
    expect(store.getSnapshot().document.revision).toBe(4);
    host.tell({ kind: 'host', categories: ['layout', 'resourceVisuals'] });
    await vi.waitFor(() => {
      expect(store.getSnapshot().document.revision).toBe(5);
    });
    stop();
  });
});

describe('the visual rules document', () => {
  it("reads each stored rule's text as it is written, whatever its strings and brackets hold", () => {
    expect(storedTexts(STORED, 'rules')).toEqual([
      SKIPPED,
      '{"id":"user/a","target":{"provider":"acme","type":"acme:widgets"},"style":{"tone":"blue"},"order":1}',
    ]);
    expect(storedTexts('{"rules":[],"version":2}', 'rules')).toEqual([]);
    expect(storedTexts('{"version":2,"packs":{"rules":[1]},"rules":[ "x" , 2 ]}', 'rules')).toEqual(
      ['"x"', '2'],
    );

    const document = documentOf(STORED);
    expect(document.revision).toBe(4);
    expect(document.disabledPacks).toEqual(['acme/platform']);
    expect(document.rules.map((stored) => stored.rule?.id)).toEqual(['user/old', 'user/a']);
  });

  it('writes the next revision of what the host holds when the change is made, and every rule the person did not touch as it is stored', async () => {
    const host = hostWith(STORED);
    const store = createVisualDocumentStore(host.client);
    const stop = store.subscribe(() => undefined);
    await vi.waitFor(() => {
      expect(store.getSnapshot().phase).toBe('ready');
    });

    // Another window wrote revision 5 since this one read the rules.
    host.store(STORED.replace('"revision":4', '"revision":5'));
    await store.change((current) => withRules(current, [rule('user/new')], [], true));

    const [written] = host.commits;
    expect(written).toBeDefined();
    const value = JSON.parse(written ?? '') as {
      revision: number;
      rules: unknown[];
      packs: unknown;
    };
    expect(value.revision).toBe(6);
    expect(value.packs).toEqual({ disabled: ['acme/platform'] });
    expect(storedTexts(written ?? '', 'rules')[0]).toBe(SKIPPED);
    expect(value.rules[2]).toEqual({ ...rule('user/new'), order: 2 });

    // A save of the same draft again (its first answer was lost) changes that rule, and adds none.
    await store.change((current) =>
      withRules(current, [rule('user/new', { label: 'New' })], [], true),
    );
    expect((JSON.parse(host.commits[1] ?? '') as { rules: unknown[] }).rules).toHaveLength(3);
    stop();
  });

  it("puts the rules in order by renumbering the ones it can read, and leaves a skipped rule's text alone", () => {
    const document = documentOf(STORED);
    const reordered = moved(
      document,
      [document.rules[1]],
      [document.rules[0]],
      -1,
      new Set(['user/old']),
    );

    expect(reordered.rules.map((stored) => stored.rule?.id)).toEqual(['user/a', 'user/old']);
    expect(reordered.rules[0]?.rule?.order).toBe(0);
    expect(reordered.rules[1]?.text).toBe(SKIPPED);
  });

  it('changes the rule the person saw wherever another window has put it since, and refuses one another window changed or deleted', () => {
    const document = documentOf(STORED);
    const seen = document.rules[1];
    const elsewhere = { ...document, rules: [storedRule(rule('user/x')), ...document.rules] };
    expect(withRules(elsewhere, [], [seen], false).rules.map((stored) => stored.rule?.id)).toEqual([
      'user/x',
      'user/old',
    ]);
    expect(
      withRules(elsewhere, [], [document.rules[0]], false).rules.map((stored) => stored.rule?.id),
    ).toEqual(['user/x', 'user/a']);

    expect(() => withRules({ ...document, rules: [document.rules[0]] }, [], [seen], false)).toThrow(
      'This rule was deleted in another window.',
    );
    const renamed = withRules(document, [{ ...rule('user/a'), label: 'Renamed' }], [seen], false);
    expect(() =>
      withRules(renamed, [{ ...rule('user/a'), enabled: false }], [seen], false),
    ).toThrow('This rule was changed in another window. Review it and try again.');
    expect(() => moved(renamed, [seen], [document.rules[0]], -1, new Set())).toThrow(
      'This rule was changed in another window. Review it and try again.',
    );
  });

  it('turns a pack back on and off, and resets to the empty document even when a stored rule is unreadable', async () => {
    const document = documentOf(STORED);
    expect(withPack(document, 'acme/platform', true).disabledPacks).toEqual([]);
    expect(withPack(document, 'acme/charts', false).disabledPacks).toEqual([
      'acme/platform',
      'acme/charts',
    ]);

    const host = hostWith('{"version":2,"revision":9,"rules":[{"id":"x"},7]}');
    const store = createVisualDocumentStore(host.client);
    await store.change(() => EMPTY_VISUAL_DOCUMENT);
    expect(host.commits).toEqual(['{"version":2,"revision":10,"rules":[]}']);
  });

  it('says what the host said when it did not apply the change', async () => {
    const host = hostWith(STORED);
    vi.mocked(host.client.commit).mockResolvedValueOnce({
      snapshot: snapshotOf(STORED),
      applied: false,
      uncertain: false,
      message: 'Visual rules changed in another window. Review them and try again.',
    });
    const store = createVisualDocumentStore(host.client);

    await expect(
      store.change((current) => withRules(current, [rule('user/new')], [], true)),
    ).rejects.toThrow('Visual rules changed in another window. Review them and try again.');
  });

  it('writes the rules of one entry as one action, in the places of those they replace', () => {
    const document = documentOf(
      JSON.stringify({
        version: 2,
        revision: 1,
        rules: ['a', 'b', 'b/part', 'c'].map((id) => rule(`user/${id}`)),
      }),
    );
    const [, b, part] = document.rules;
    const ids = (held: typeof document) => held.rules.map((stored) => stored.rule?.id);
    const next = withRules(
      document,
      [rule('user/b', { label: 'B' }), rule('user/b/other')],
      [b, part],
      false,
    );
    expect(ids(next)).toEqual(['user/a', 'user/b', 'user/c', 'user/b/other']);
    expect(ids(withRules(document, [], [b, part], false))).toEqual(['user/a', 'user/c']);
    expect(ids(moved(document, [b, part], [document.rules[3]], 1, new Set()))).toEqual([
      'user/a',
      'user/c',
      'user/b',
      'user/b/part',
    ]);
  });

  it('keeps the styles of types as they are stored, and a document without them has none', async () => {
    expect(documentOf(STORED).types).toEqual([]);
    const style =
      '{ "style": {"tone":"red"}, "target": {"provider":"acme","type":"acme:widgets"} }';
    const host = hostWith(`{"version":2,"revision":1,"rules":[],"types":[${style}]}`);
    const store = createVisualDocumentStore(host.client);
    const target = { provider: 'acme', type: 'acme:gadgets' };
    await store.change((held) => withType(held, target, { tone: 'blue' }, undefined));
    expect(storedTexts(host.commits[0] ?? '', 'types')).toEqual([
      style,
      JSON.stringify({ target, style: { tone: 'blue' } }),
    ]);

    const held = documentOf(host.commits[0] ?? '');
    expect(withType(held, target, undefined, held.types[1]).types).toEqual([held.types[0]]);
    expect(() => withType(held, target, undefined, { text: 'other', rule: undefined })).toThrow(
      'This visual was changed in another window.',
    );
  });
});
