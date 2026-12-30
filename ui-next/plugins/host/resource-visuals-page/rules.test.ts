import { describe, expect, it, vi } from 'vitest';
import { category, setting } from '../../../shell/settings/model/testing';
import type { HostCommit, HostSnapshot, SettingsChange } from '../../../shell/settings/model/types';
import {
  createVisualDocumentStore,
  documentOf,
  EMPTY_VISUAL_DOCUMENT,
  followed,
  moved,
  overridesText,
  OVERRIDES_SETTING,
  UNSEEN,
  visualProblem,
  storedRule,
  storedTexts,
  VISUAL_SETTING,
  withPack,
  withEntry,
  withType,
  type StoredRule,
  type VisualRule,
  type VisualSettingsClient,
} from './rules';

// The host refuses a commit of the visual rules unless its revision is the stored one plus one, and refuses any rule the commit makes invalid; it lets a stored rule that no longer validates through only when
// the commit carries its text unchanged (compared after JSON compaction, escapes and key order included). These tests hold the editor to that: a write is the next revision of what the host holds at the
// time, a rule the person did not touch is written back as it is stored, and a change names the rule the person saw, not a place in a list another window may have changed. Invented names (Acme, widgets).

const snapshotOf = (text: string, overrides = '{"version":1}'): HostSnapshot => ({
  categories: {
    resourceVisuals: category('resourceVisuals', 'Resource Visuals', '', 'paintbrush', [
      setting('configuration', 'text', 'Resource visual rules', '', text),
      setting('overrides', 'text', 'Changed packs', '', overrides),
    ]),
  },
});

function hostWith(initial: string, overrides?: string) {
  let stored = initial;
  const commits: string[] = [];
  const told = new Set<(change: SettingsChange) => void>();
  const client: VisualSettingsClient = {
    snapshot: vi.fn(async () => snapshotOf(stored, overrides)),
    commit: vi.fn(async (_scope, values): Promise<HostCommit> => {
      const text = values[VISUAL_SETTING];
      if (typeof text !== 'string') {
        throw new Error('no document');
      }

      commits.push(text);
      stored = text;
      return {
        snapshot: snapshotOf(stored, overrides),
        applied: true,
        uncertain: false,
        message: '',
      };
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

const seen = (...rules: readonly StoredRule[]) => ({ ...UNSEEN, rules });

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
    await store.change((current) =>
      withEntry(current, { rules: [rule('user/new')] }, UNSEEN, true),
    );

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

    // The same save again, whose first answer was lost, writes the same: another one of that id was not seen.
    await store.change((current) =>
      withEntry(current, { rules: [rule('user/new', { order: 2 })] }, UNSEEN),
    );
    expect((JSON.parse(host.commits[1] ?? '') as { rules: unknown[] }).rules).toHaveLength(3);
    await expect(
      store.change((current) =>
        withEntry(current, { rules: [rule('user/new', { label: 'New' })] }, UNSEEN),
      ),
    ).rejects.toThrow('This rule was changed in another window. Review it and try again.');
    expect(host.commits).toHaveLength(2);
    stop();
  });

  it('moves an entry past its neighbour, its parts with one order, and leaves every other rule as it is', () => {
    const text = JSON.stringify({
      version: 2,
      revision: 1,
      rules: [
        rule('user/a'),
        rule('user/acme/pack/rule', { order: 7 }),
        rule('user/b', { order: 1 }),
        rule('user/b/part', { order: 2, part: 'part' }),
        rule('user/c', { order: 3 }),
      ],
    });
    const document = documentOf(text);
    const [a, over, b, part, c] = document.rules as readonly [
      StoredRule,
      StoredRule,
      StoredRule,
      StoredRule,
      StoredRule,
    ];
    const orders = (held: typeof document) =>
      held.rules.map((stored) => [stored.rule?.id, stored.rule?.order]);
    expect(orders(moved(document, [[a], [b, part], [c]], 1, -1, new Set()))).toEqual([
      ['user/b', 0],
      ['user/acme/pack/rule', 7],
      ['user/b/part', 0],
      ['user/a', 1],
      ['user/c', 2],
    ]);
    const skipped = moved(document, [[a], [b, part], [c]], 1, 1, new Set(['user/c']));
    expect(skipped.rules).toContain(c);
    expect(skipped.rules[1]).toBe(over);
  });

  it('changes the rule the person saw wherever another window has put it since, and refuses one another window changed or deleted', () => {
    const document = documentOf(STORED);
    const [old, a] = document.rules as readonly [StoredRule, StoredRule];
    const elsewhere = { ...document, rules: [storedRule(rule('user/x')), ...document.rules] };
    const none = { rules: [] };
    expect(withEntry(elsewhere, none, seen(a)).rules).toEqual([elsewhere.rules[0], old]);
    expect(withEntry(elsewhere, none, seen(old)).rules).toEqual([elsewhere.rules[0], a]);
    expect(() => withEntry({ ...document, rules: [old] }, none, seen(a))).toThrow(
      'This rule was deleted in another window.',
    );
    const changed = 'This rule was changed in another window. Review it and try again.';
    const renamed = withEntry(
      document,
      { rules: [{ ...rule('user/a'), label: 'Renamed' }] },
      seen(a),
    );
    expect(() => withEntry(renamed, { rules: [rule('user/a')] }, seen(a))).toThrow(changed);
    expect(() => moved(renamed, [[old], [a]], 1, -1, new Set())).toThrow(changed);
  });

  it('refuses to write over a rule, a style of a type or a change of a pack that the person did not see', () => {
    const target = { provider: 'acme', type: 'acme:widgets' };
    const held = documentOf(
      STORED,
      JSON.stringify({
        version: 1,
        types: [{ target, style: { tone: 'red' } }],
        packs: [{ rule: 'acme/a', off: true }],
      }),
    );
    const changed = 'This rule was changed in another window.';
    expect(() => withEntry(held, { rules: [rule('user/a')] }, UNSEEN)).toThrow(changed);
    expect(() =>
      withEntry(held, { rules: [], changes: [{ rule: 'acme/a', own: true }] }, UNSEEN),
    ).toThrow(changed);
    expect(() => withType(held, target, { tone: 'blue' }, undefined)).toThrow(changed);
  });

  it('gives a draft what this window made of the rules that it saw, and nothing of what another window made', () => {
    const before = documentOf(STORED);
    const [, a] = before.rules as readonly [StoredRule, StoredRule];
    const after = withEntry(before, { rules: [rule('user/a', { enabled: false })] }, seen(a));
    expect(followed(seen(a), before, after).rules).toEqual([after.rules[1]]);
    const other = storedRule(rule('user/a', { label: 'Theirs' }));
    expect(followed(seen(other), before, after).rules).toEqual([other]);
  });

  it('takes one of two rules with one id away by itself, and of a member that is there twice reads the last', () => {
    const twice = documentOf(
      `{"version":2,"revision":1,"rules":[1],"rules":[${JSON.stringify(rule('user/a'))},${JSON.stringify(rule('user/a', { label: 'B' }))}]}`,
    );
    expect(twice.rules.map(({ rule: held }) => held?.label)).toEqual([undefined, 'B']);
    expect(twice.rules[0]?.text).toBe(JSON.stringify(rule('user/a')));
    expect(withEntry(twice, { rules: [] }, seen(twice.rules[1])).rules).toEqual([twice.rules[0]]);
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
      store.change((current) => withEntry(current, { rules: [rule('user/new')] }, UNSEEN, true)),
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
    const [, b, part] = document.rules as readonly [StoredRule, StoredRule, StoredRule];
    const ids = (held: typeof document) => held.rules.map((stored) => stored.rule?.id);
    const next = withEntry(
      document,
      { rules: [rule('user/b', { label: 'B' }), rule('user/b/other')] },
      seen(b, part),
    );
    expect(ids(next)).toEqual(['user/a', 'user/b', 'user/b/other', 'user/c']);
    expect(ids(withEntry(document, { rules: [] }, seen(b, part)))).toEqual(['user/a', 'user/c']);
    const fresh = withEntry(
      document,
      { rules: [rule('user/d'), rule('user/d/part')] },
      UNSEEN,
      true,
    );
    expect(fresh.rules.slice(-2).map(({ rule: held }) => held?.order)).toEqual([1, 1]);
  });

  it('keeps what it changes of the packs in a document of its own, each entry as it is stored', async () => {
    expect(documentOf(STORED).types).toEqual([]);
    const style =
      '{ "style": {"tone":"red"}, "target": {"provider":"acme","type":"acme:widgets"} }';
    const off = '{ "off": true, "rule": "acme/a" }';
    const host = hostWith(STORED, `{"version":1,"types":[${style}],"packs":[${off}]}`);
    const store = createVisualDocumentStore(host.client);
    const target = { provider: 'acme', type: 'acme:gadgets' };
    await store.change((held) => withType(held, target, { tone: 'blue' }, undefined));
    const [values] = vi.mocked(host.client.commit).mock.calls.map(([, sent]) => sent);
    expect(values?.[OVERRIDES_SETTING]).toBe(
      `{"version":1,"types":[${style},${JSON.stringify({ target, style: { tone: 'blue' } })}],"packs":[${off}]}`,
    );
    // The rules go with it: their revision orders the changes of both.
    expect(values?.[VISUAL_SETTING]).toBe(STORED.replace('"revision":4', '"revision":5'));

    await store.change((held) => withPack(held, 'acme/charts', false));
    const [, second] = vi.mocked(host.client.commit).mock.calls.map(([, sent]) => sent);
    expect(Object.keys(second ?? {})).toEqual([VISUAL_SETTING]);
    expect(overridesText(documentOf(STORED, '{"version":2,"types":[]}'))).toBe('{"version":1}');
  });
});

describe('a damaged document of what is changed of the packs', () => {
  it('costs nothing of the rules, and is told from none', () => {
    const rules =
      '{"version":2,"revision":3,"rules":[{"id":"user/a","target":{"provider":"acme","type":"*"},"style":{}}]}';
    for (const broken of ['{', '[]', '{"version":2}']) {
      expect(documentOf(rules, broken)).toMatchObject({ damaged: true, types: [], changes: [] });
      expect(documentOf(rules, broken).rules).toHaveLength(1);
    }

    expect(documentOf(rules, '{"version":1}').damaged).toBeUndefined();
  });
});

describe('the words of a call that failed', () => {
  it.each(['Failed to fetch', 'Load failed'])('are not the browser’s: %s', (said) => {
    expect(visualProblem(new TypeError(said), 'Not read.')).toBe('Not read.');
  });

  it.each([
    [
      'rpc error: code = Aborted desc = Visual rules changed in another window. Review them and try again.',
      'Visual rules changed in another window. Review them and try again.',
    ],
    ['rpc error: code = Unavailable desc = error reading from server: EOF', 'Connection lost'],
    ['rpc error: code = Internal desc = ', 'Not saved.'],
    ['Choose the image again.', 'Choose the image again.'],
  ])('are for a person: %s', (said, words) => {
    expect(visualProblem(new Error(said), 'Not saved.')).toBe(words);
  });
});
