import type { EditorCompletionItem } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import { wordsOf } from '@omniviewdev/runtime/ui/testing';
import { completeStatement, NOTHING, TRIGGERS, type Vocabulary } from './complete';

// What the editor offers at the caret, over a catalog the test invents: the kinds with the names their plugin gives them, how they are joined, and which label keys they carry. The caret is written `§` in the text of a case. An item is a name, a number and a glyph.

const VOCABULARY: Vocabulary = {
  kinds: [
    { token: 'acme:/widgets', name: 'Widget', count: 312 },
    { token: 'acme:/gadgets', name: 'Gadget', count: 1204 },
    { token: 'acme:/sprockets', name: 'Sprocket', count: 87 },
    { token: 'Host', name: 'Host', count: 4 },
  ],
  types: [
    { token: 'owns', count: 900 },
    { token: 'runs_on', count: 40 },
    { token: 'member_of', count: 7 },
  ],
  labelKeys: [
    { key: 'app', count: 500 },
    { key: 'tier', count: 300 },
    { key: 'app.acme.io/name', count: 12 },
  ],
  joins: [
    { type: 'owns', from: 'acme:/widgets', to: 'acme:/gadgets', count: 800 },
    { type: 'owns', from: 'acme:/gadgets', to: 'acme:/sprockets', count: 100 },
    { type: 'runs_on', from: 'acme:/gadgets', to: 'Host', count: 40 },
    { type: 'member_of', from: 'acme:/sprockets', to: 'acme:/widgets', count: 7 },
  ],
  carriers: [
    { kind: 'acme:/widgets', key: 'tier', count: 250 },
    { kind: 'acme:/widgets', key: 'app', count: 100 },
    { kind: 'acme:/gadgets', key: 'app', count: 300 },
  ],
  provider: 'acme',
  shown: '1764583200000000',
  start: '1764000000000000',
};

function offer(
  marked: string,
  vocabulary: Vocabulary = VOCABULARY,
  trigger?: string,
): readonly EditorCompletionItem[] {
  const offset = marked.indexOf('§');
  return completeStatement(vocabulary, {
    text: marked.slice(0, offset) + marked.slice(offset + 1),
    offset,
    ...(trigger === undefined ? {} : { trigger }),
  });
}

const labels = (marked: string, vocabulary: Vocabulary = VOCABULARY, trigger?: string): string[] =>
  offer(marked, vocabulary, trigger).map((item) => item.label);

describe('the kinds offered after the colon of a node pattern', () => {
  it('are every kind of the catalog, by the name its plugin gives it, the token beside it when it is another, and how many there are', () => {
    const items = offer('MATCH (n:§');

    expect(items.map((item) => [item.label, item.detail, item.description])).toEqual([
      ['Gadget', 'acme:/gadgets', '1204'],
      ['Host', undefined, '4'],
      ['Sprocket', 'acme:/sprockets', '87'],
      ['Widget', 'acme:/widgets', '312'],
    ]);
    expect(items.every((item) => item.kind === 'class')).toBe(true);
  });

  it('put the token in backticks in the place of what is typed, and are matched by the name and by the token', () => {
    const widget = offer('MATCH (n:Wid§get) RETURN n').find((item) => item.label === 'Widget');

    expect(widget).toMatchObject({
      insert: '`acme:/widgets`',
      filter: 'Widget acme:/widgets',
      start: 9,
      end: 15,
    });
    expect(offer('MATCH (n:§').find((item) => item.label === 'Host')?.insert).toBe('`Host`');
  });

  it('put the token inside backticks that are there, closing them when they are not closed, a backtick of a token written twice', () => {
    const vocabulary: Vocabulary = {
      ...VOCABULARY,
      kinds: [{ token: 'odd`kind', name: 'Odd', count: 1 }],
    };

    expect(offer('MATCH (n:`§`)', vocabulary)[0]).toMatchObject({
      insert: 'odd``kind',
      start: 10,
      end: 10,
    });
    expect(offer('MATCH (n:`od§`)', vocabulary)[0]).toMatchObject({
      insert: 'odd``kind',
      start: 10,
      end: 12,
    });
    expect(offer('MATCH (n:`od§', vocabulary)[0]).toMatchObject({
      insert: 'odd``kind`',
      start: 10,
      end: 12,
    });
    expect(offer('MATCH (n:§', vocabulary)[0]?.insert).toBe('`odd``kind`');
  });

  it('carry the plugin’s glyph for the kind, which the editor resolves in the window’s visual source, and the generic one while the provider is not known', () => {
    expect(offer('MATCH (n:§')[0]?.glyph).toEqual({
      type: 'type:acme/acme:/gadgets',
      fallback: 'box',
    });
    expect(offer('MATCH (n:§', { ...VOCABULARY, provider: '' })[0]?.glyph).toEqual({
      fallback: 'box',
    });
  });

  it('are none while the catalog has not been read, and the rest of the language is offered all the same', () => {
    expect(offer('MATCH (n:§', NOTHING)).toEqual([]);
    expect(labels('§', NOTHING)).toContain('MATCH');
  });

  it('are ordered by name, whatever the case of the names', () => {
    const vocabulary: Vocabulary = {
      ...VOCABULARY,
      kinds: [
        { token: 'b', name: 'beta', count: 1 },
        { token: 'a', name: 'Alpha', count: 2 },
        { token: 'c', name: 'Zeta', count: 3 },
      ],
    };

    expect(labels('MATCH (n:§', vocabulary)).toEqual(['Alpha', 'beta', 'Zeta']);
  });
});

describe('the types offered after the colon of a relationship', () => {
  it('are the types of the catalog, with how many there are, and the token in backticks', () => {
    const items = offer('MATCH (n)-[r:§');

    expect(items.map((item) => [item.label, item.description, item.insert])).toEqual([
      ['owns', '900', '`owns`'],
      ['runs_on', '40', '`runs_on`'],
      ['member_of', '7', '`member_of`'],
    ]);
    expect(
      items.every((item) => item.kind === 'type' && item.glyph?.fallback === 'waypoints'),
    ).toBe(true);
  });

  it('are those that join the kind of the node before them first, the most numerous first, and the rest after', () => {
    expect(labels('MATCH (n:`acme:/sprockets`)-[r:§')).toEqual(['owns', 'member_of', 'runs_on']);
    expect(labels('MATCH (n:`acme:/widgets`)-[r:§')).toEqual(['owns', 'member_of', 'runs_on']);
    expect(labels('MATCH (n:Host)-[r:§')).toEqual(['runs_on', 'owns', 'member_of']);
  });

  it('are those that join both ends first when the pattern names both, then those that join one, then the rest', () => {
    expect(labels('MATCH (n:`acme:/gadgets`)-[r:§]-(m:Host)')).toEqual([
      'runs_on',
      'owns',
      'member_of',
    ]);
    expect(labels('MATCH (n:`acme:/sprockets`)-[r:§]-(m:`acme:/widgets`)')).toEqual([
      'member_of',
      'owns',
      'runs_on',
    ]);
    expect(labels('MATCH (n:Host)-[r:§]->(m:`acme:/gadgets`)')).toEqual([
      'runs_on',
      'owns',
      'member_of',
    ]);
  });

  it('read a kind written as the page names it as the kind it names, so that a statement that finds nothing is still helped', () => {
    expect(labels('MATCH (n:Host)-[r:§')).toEqual(['runs_on', 'owns', 'member_of']);
    expect(labels('MATCH (n:sprocket)-[r:§')).toEqual(['owns', 'member_of', 'runs_on']);
  });

  it('are a kind of node’s, taken from a variable bound before, where the node of the relationship names only the variable', () => {
    expect(labels('MATCH (h:Host), (h)-[r:§')).toEqual(['runs_on', 'owns', 'member_of']);
  });

  it('include a type the list does not hold when a join names it, counted from the joins', () => {
    const vocabulary: Vocabulary = {
      ...VOCABULARY,
      types: [{ token: 'owns', count: 900 }],
      joins: [
        ...VOCABULARY.joins,
        { type: 'selects', from: 'Host', to: 'acme:/widgets', count: 5 },
        { type: 'selects', from: 'Host', to: 'acme:/gadgets', count: 3 },
      ],
    };

    expect(
      offer('MATCH (n:Host)-[r:§', vocabulary).map((item) => [item.label, item.description]),
    ).toEqual([
      ['runs_on', '40'],
      ['selects', '8'],
      ['owns', '900'],
      ['member_of', '7'],
    ]);
  });

  it('are offered after a bar of the alternatives, in the same order', () => {
    expect(labels('MATCH (n:`acme:/sprockets`)-[r:owns|§')).toEqual([
      'owns',
      'member_of',
      'runs_on',
    ]);
  });
});

describe('the properties offered after the point of a variable', () => {
  const NODE_RETURN = [
    'kind',
    'scope',
    'name',
    'labels',
    'attrs',
    'keys',
    'valid_from',
    'valid_to',
    'end_reason',
    'incarnation',
    'event_time',
    'end_event_time',
    'source_revision',
    'stub',
  ];

  it('are all of a node’s to return, a property each, with the glyph of a property', () => {
    const items = offer('MATCH (n:Widget) RETURN n.§');

    expect(items.map((item) => item.label)).toEqual(NODE_RETURN);
    expect(
      items.every((item) => item.kind === 'property' && item.glyph?.fallback === 'columns'),
    ).toBe(true);
    expect(offer('MATCH (n) RETURN n.na§').map((item) => [item.start, item.end])[0]).toEqual([
      19, 21,
    ]);
  });

  it('are the ones a condition may test when one is being written, and keys, which can be tested with `IN`', () => {
    expect(labels('MATCH (n:Widget) WHERE n.§')).toEqual([
      'kind',
      'scope',
      'name',
      'labels',
      'attrs',
      'keys',
    ]);
    expect(labels('MATCH (n) WHERE n.x = 1 AND n.§')).toEqual([
      'kind',
      'scope',
      'name',
      'labels',
      'attrs',
      'keys',
    ]);
    expect(labels('CALL graph.history({}, 1, 2) YIELD version WHERE version.§')).toEqual(
      NODE_RETURN,
    );
  });

  it('are a relationship’s few to return, and none to test', () => {
    expect(labels('MATCH (n)-[r]-(m) RETURN r.§')).toEqual([
      'label',
      'origin',
      'valid_from',
      'valid_to',
    ]);
    expect(labels('MATCH (n)-[r]-(m) WHERE r.§')).toEqual([]);
  });

  it('are a node’s for a variable that is no pattern’s, unless it is a column that a procedure yields as an edge, which has a relationship’s', () => {
    expect(labels('MATCH (n) RETURN x.§')).toEqual(NODE_RETURN);
    expect(labels('CALL graph.neighbours({}, {}) YIELD edge, node RETURN node.§')).toEqual(
      NODE_RETURN,
    );
    expect(labels('CALL graph.neighbours({}, {}) YIELD edge, node RETURN edge.§')).toEqual([
      'label',
      'origin',
      'valid_from',
      'valid_to',
    ]);
    expect(labels('CALL graph.neighbours({}, {}) YIELD edge AS e, node AS n RETURN e.§')).toEqual([
      'label',
      'origin',
      'valid_from',
      'valid_to',
    ]);
    expect(labels('MATCH (n) RETURN constructor.§')).toEqual(NODE_RETURN);
  });

  it('are the keys of the map of a node pattern: those a pattern may name', () => {
    expect(labels('MATCH (n {§')).toEqual(['kind', 'scope', 'name', 'labels', 'attrs']);
    expect(labels("MATCH (n:Widget {name: 'x', §")).toEqual([
      'kind',
      'scope',
      'name',
      'labels',
      'attrs',
    ]);
  });
});

describe('the label keys offered after `labels.`', () => {
  it('are the keys the kind of the variable carries, the most numerous first, with how many resources carry each', () => {
    const items = offer('MATCH (n:`acme:/widgets`) RETURN n.labels.§');

    expect(items.map((item) => [item.label, item.description, item.insert])).toEqual([
      ['tier', '250', '`tier`'],
      ['app', '100', '`app`'],
    ]);
    expect(
      items.every((item) => item.kind === 'field' && item.glyph?.fallback === 'bookmark'),
    ).toBe(true);
    expect(labels('MATCH (n:Widget) WHERE n.labels.§')).toEqual(['tier', 'app']);
  });

  it('are every key of the catalog when the kind is not known, or the history has not said which kind carries which', () => {
    expect(labels('MATCH (n) RETURN n.labels.§')).toEqual(['app', 'tier', 'app.acme.io/name']);
    expect(labels('MATCH (n:Host) RETURN n.labels.§')).toEqual(['app', 'tier', 'app.acme.io/name']);
    expect(
      labels('MATCH (n:`acme:/widgets`) RETURN n.labels.§', { ...VOCABULARY, carriers: [] }),
    ).toEqual(['app', 'tier', 'app.acme.io/name']);
  });

  it('are written in backticks, so that a key with a character the language reads as its own is one', () => {
    expect(offer('MATCH (n) RETURN n.labels.§').map((item) => item.insert)).toEqual([
      '`app`',
      '`tier`',
      '`app.acme.io/name`',
    ]);
    expect(
      offer('MATCH (n) RETURN n.labels.`ti§`').find((item) => item.label === 'tier')?.insert,
    ).toBe('tier');
  });

  it('are none for the labels of a relationship, nor for attributes, whose names the page does not hold', () => {
    expect(offer('MATCH (n)-[r]-(m) RETURN r.labels.§')).toEqual([]);
    expect(offer('MATCH (n) RETURN n.attrs.§')).toEqual([]);
  });
});

describe('the procedures offered after `CALL`', () => {
  const ORDER = [
    'history',
    'changes',
    'diff',
    'neighbours',
    'traverse',
    'coverage',
    'catalog',
    'find',
  ];

  it('include the prefix after `CALL` and omit it after `CALL graph.`, with what each takes beside it', () => {
    expect(labels('CALL §')).toEqual(ORDER.map((name) => `graph.${name}`));
    expect(labels('CALL graph.§')).toEqual(ORDER);
    expect(offer('CALL graph.§').map((item) => item.detail)).toEqual([
      '(node, from, to)',
      '(roots, options, from, to)',
      '(roots, options, a, b)',
      '(roots, options)',
      '(roots, options)',
      '(populations, from, to)',
      '(options)',
      '(options)',
    ]);
    expect(offer('CALL graph.§').map((item) => item.insert)).toEqual(ORDER);
  });

  it('are offered for the word being typed, and open no list for another prefix', () => {
    expect(offer('CALL gra§')[0]).toMatchObject({ label: 'graph.history', start: 5, end: 8 });
    expect(offer('CALL graph.hi§')[0]).toMatchObject({ label: 'history', start: 11, end: 13 });
    expect(offer('CALL other.§')).toEqual([]);
  });

  it('are the facets of the catalog where it is asked for one, in quotes or inside the ones that are there', () => {
    expect(offer('CALL graph.catalog({facet: §').map((item) => [item.label, item.insert])).toEqual([
      ['populations', "'populations'"],
      ['edgeTypes', "'edgeTypes'"],
      ['labelKeys', "'labelKeys'"],
    ]);
    expect(offer("CALL graph.catalog({facet: '§'})").map((item) => item.insert)).toEqual([
      'populations',
      'edgeTypes',
      'labelKeys',
    ]);
    expect(offer("CALL graph.catalog({facet: 'ed§").map((item) => item.insert)).toEqual([
      "populations'",
      "edgeTypes'",
      "labelKeys'",
    ]);
    expect(offer('CALL graph.catalog({kind: §')).toEqual([]);
  });
});

describe('the times offered after `AS OF`', () => {
  it('are now, the time the page shows and where the history starts, each with its name, and a glyph for each of the two that are instants', () => {
    const items = offer('AS OF §');

    expect(items.map((item) => [item.label, item.detail, item.glyph?.fallback])).toEqual([
      ['now()', undefined, undefined],
      ["'2025-12-01T10:00:00Z'", 'Shown', 'clock'],
      ["'2025-11-24T16:00:00Z'", 'History starts', 'history'],
    ]);
    expect(items.map((item) => item.insert)).toEqual([
      'now()',
      "'2025-12-01T10:00:00Z'",
      "'2025-11-24T16:00:00Z'",
    ]);
  });

  it('are fewer when the page shows no past time, or knows no start, or both are the same instant', () => {
    expect(labels('AS OF §', { ...VOCABULARY, shown: undefined })).toEqual([
      'now()',
      "'2025-11-24T16:00:00Z'",
    ]);
    expect(labels('AS OF §', { ...VOCABULARY, start: undefined })).toEqual([
      'now()',
      "'2025-12-01T10:00:00Z'",
    ]);
    expect(labels('AS OF §', { ...VOCABULARY, start: VOCABULARY.shown })).toEqual([
      'now()',
      "'2025-12-01T10:00:00Z'",
    ]);
    expect(labels('AS OF §', NOTHING)).toEqual(['now()']);
    expect(labels('AS OF §', { ...VOCABULARY, shown: 'soon', start: '' })).toEqual(['now()']);
  });

  it('are a duration after a time and its sign, as a template with the place to write it', () => {
    expect(offer('AS OF now() - §')[0]).toMatchObject({
      label: 'duration',
      detail: "('PT1H')",
      insert: "duration('${1:PT1H}')",
      snippet: true,
    });
    expect(offer('AS OF now() + §')).toHaveLength(1);
  });
});

describe('the words offered where the grammar expects one', () => {
  it('are the starts of a statement, and two statements to begin from, where there is nothing yet', () => {
    const items = offer('§');

    expect(items.map((item) => item.label)).toEqual([
      'MATCH',
      'CALL',
      'AS OF',
      'MATCH RETURN',
      'MATCH -[]- RETURN',
    ]);
    expect(items.slice(3).every((item) => item.kind === 'snippet' && item.snippet === true)).toBe(
      true,
    );
    expect(items[3]?.insert).toBe('MATCH (${1:n}:${2:Kind}) RETURN ${1:n} LIMIT ${3:25}');
  });

  it('are taken with the space that a name or a time follows, and open the list again for it', () => {
    const [match, call, asOf] = offer('§');

    expect(match).toMatchObject({ insert: 'MATCH' });
    expect(match).not.toHaveProperty('retrigger');
    expect(call).toMatchObject({ insert: 'CALL ', retrigger: true });
    expect(asOf).toMatchObject({ insert: 'AS OF ', retrigger: true });
  });

  it('are the clauses that follow the one that was written, and the operators of a condition', () => {
    expect(labels('MATCH (n) §')).toEqual(['WHERE', 'RETURN']);
    expect(labels('MATCH (n) WHERE n.x §')).toEqual([
      'STARTS WITH',
      'IN',
      'IS NULL',
      'IS NOT NULL',
    ]);
    expect(labels('MATCH (n) WHERE n.x = 1 §')).toEqual(['AND', 'RETURN']);
    expect(labels('MATCH (n) WHERE (n.x = 1 §')).toEqual(['AND']);
    expect(labels('MATCH (n) WHERE n.x IS §')).toEqual(['NULL', 'NOT NULL']);
    expect(labels('MATCH (n) WHERE n.x IS NOT §')).toEqual(['NULL']);
    expect(labels('MATCH (n) WHERE n.x STARTS §')).toEqual(['WITH']);
    expect(labels('MATCH (n) RETURN n.x §')).toEqual(['AS', 'ORDER BY', 'LIMIT']);
    expect(labels('MATCH (n) RETURN n.x ORDER §')).toEqual(['BY']);
    expect(labels('MATCH (n) RETURN n.x ORDER BY n.x §')).toEqual(['ASC', 'DESC', 'LIMIT']);
    expect(labels('CALL graph.catalog({}) §')).toEqual(['YIELD', 'RETURN']);
    expect(labels('CALL graph.catalog({}) YIELD type §')).toEqual(['AS', 'WHERE', 'RETURN']);
    expect(labels('AS OF now() §')).toEqual(['MATCH', 'CALL']);
    expect(labels('AS §')).toEqual(['OF']);
    expect(labels('MATCH (n) RETURN §').slice(0, 1)).toEqual(['DISTINCT']);
  });

  it('are the functions, the variables of the patterns and the three literals where a value is expected, and the one function that starts a path where a pattern does', () => {
    const items = offer('MATCH (n:`acme:/widgets`)-[r]-(m) RETURN §');
    const names = items.map((item) => item.label);

    expect(names).toEqual([
      'DISTINCT',
      'n',
      'r',
      'm',
      'type',
      'elementId',
      'id',
      'labels',
      'length',
      'nodes',
      'relationships',
      'count',
      'now',
      'duration',
      'shortestPath',
      'true',
      'false',
      'null',
    ]);
    expect(items.find((item) => item.label === 'n')).toMatchObject({
      kind: 'variable',
      detail: 'acme:/widgets',
    });
    expect(items.find((item) => item.label === 'type')).toMatchObject({
      kind: 'function',
      detail: '(r)',
      insert: 'type($0)',
      snippet: true,
    });
    expect(items.find((item) => item.label === 'now')?.insert).toBe('now()');
    expect(labels('MATCH §')).toEqual(['shortestPath']);
    expect(labels('MATCH (n) WHERE §')).toContain('n');
    expect(labels('MATCH (a:A), (n {name: §')).toContain('a');
  });

  it('are none where a name, a number or a column stands: in a node pattern, after `AS`, after `LIMIT`, after `YIELD`', () => {
    expect(offer('MATCH (§')).toEqual([]);
    expect(offer('MATCH (n:Widget) WHERE n.x = 1 AND (§').map((item) => item.label)).toContain('n');
    expect(offer('MATCH (n)-[§')).toEqual([]);
    expect(offer('MATCH (n) RETURN n AS §')).toEqual([]);
    expect(offer('MATCH (n) RETURN n LIMIT §')).toEqual([]);
    expect(offer('CALL graph.catalog({}) YIELD §')).toEqual([]);
  });

  it('are those of the statement that follows a `;`', () => {
    expect(labels('MATCH (n) RETURN n; §')).toEqual([
      'MATCH',
      'CALL',
      'AS OF',
      'MATCH RETURN',
      'MATCH -[]- RETURN',
    ]);
  });
});

describe('the characters that open the list', () => {
  it('open it for the kind of name each is typed for, and for no other', () => {
    expect(labels('MATCH (n:§', VOCABULARY, ':')).toHaveLength(4);
    expect(labels('MATCH (n)-[r:§', VOCABULARY, ':')).toHaveLength(3);
    expect(labels('CALL graph.catalog({facet: §', VOCABULARY, ':')).toHaveLength(3);
    expect(labels('MATCH (n)-[r:owns|§', VOCABULARY, '|')).toHaveLength(3);
    expect(labels('MATCH (n) RETURN n.§', VOCABULARY, '.')).toHaveLength(14);
    expect(labels('MATCH (n) RETURN n.labels.§', VOCABULARY, '.')).toHaveLength(3);
    expect(labels('CALL graph.§', VOCABULARY, '.')).toEqual(labels('CALL graph.§'));
    expect(labels('CALL §', VOCABULARY, ' ')).toEqual(labels('CALL §'));
    expect(labels('AS OF §', VOCABULARY, ' ')).toHaveLength(3);
  });

  it('open nothing where the grammar expects something else: a colon of a map, a point after a call, a space after a value', () => {
    expect(labels('MATCH (n {name: §', VOCABULARY, ':')).toEqual([]);
    expect(labels('MATCH (n) RETURN count(n).§', VOCABULARY, '.')).toEqual([]);
    expect(labels('MATCH (n) §', VOCABULARY, ' ')).toEqual([]);
    expect(labels('MATCH (n) RETURN §', VOCABULARY, ' ')).toEqual([]);
    expect(labels('§', VOCABULARY, ' ')).toEqual([]);
    expect(labels('MATCH (n) RETURN n.§', VOCABULARY, ':')).toEqual([]);
    expect(labels('MATCH (n:§', VOCABULARY, '.')).toEqual([]);
    expect(labels('CALL graph.§', VOCABULARY, ' ')).toEqual([]);
  });

  it('are the ones the language is registered with', () => {
    expect([...TRIGGERS].toSorted()).toEqual([' ', '.', ':', '|']);
  });
});

describe('an offer', () => {
  const CASES = [
    'MATCH (n:§',
    'MATCH (n)-[r:§',
    'MATCH (n) RETURN n.§',
    'MATCH (n:`acme:/widgets`) RETURN n.labels.§',
    'CALL §',
    'CALL graph.§',
    'CALL graph.catalog({facet: §',
    'AS OF §',
    'AS OF now() - §',
    '§',
    'MATCH (n) §',
    'MATCH (n) WHERE n.x §',
    'MATCH (n) RETURN n.x §',
    'MATCH (n) RETURN §',
    'MATCH (n {§',
  ];

  it.each(CASES)('is a name, a number and a glyph, and no sentence, at %j', (marked) => {
    for (const item of offer(marked)) {
      // What a function or a procedure takes is code, a list of the names that go in the brackets, and is not counted in words: it is held to be that, and nothing else.
      const code =
        (item.kind === 'function' || item.kind === 'method') && item.detail !== undefined;
      if (code) {
        expect(item.detail, marked).toMatch(/^\([\w', ]*\)$/u);
      }

      for (const text of [item.label, code ? '' : (item.detail ?? ''), item.description ?? '']) {
        expect(wordsOf(text).length, `${marked}: ${text}`).toBeLessThanOrEqual(3);
      }
    }
  });

  it.each(CASES)(
    'is made from what is in memory, at once, and replaces the word that is being typed at %j',
    (marked) => {
      const offset = marked.indexOf('§');
      const items = completeStatement(VOCABULARY, { text: marked.replace('§', ''), offset });

      expect(Array.isArray(items)).toBe(true);
      for (const item of items) {
        expect(item.start).toBeLessThanOrEqual(offset);
        expect(item.end).toBeGreaterThanOrEqual(offset);
      }
    },
  );

  it('is a duration, in a statement of a line break, as on one line', () => {
    expect(labels('MATCH (a:`acme:/widgets`)\n-[r:§')).toEqual(['owns', 'member_of', 'runs_on']);
  });
});
