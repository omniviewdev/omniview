import { describe, expect, it } from 'vitest';
import { analyse, contextAt, type Binding, type Context } from './context';

// What a statement says that completion needs (which variable stands for what, the kinds at the ends of a relationship) and what the grammar expects at the caret. The caret is written `§` in the text of a case.

const caret = (marked: string): { readonly text: string; readonly offset: number } => {
  const offset = marked.indexOf('§');
  return { text: marked.slice(0, offset) + marked.slice(offset + 1), offset };
};

/** The context at the caret, with what is being typed (the text the completion would replace, and how it is quoted). */
function at(marked: string): {
  readonly kind: Context['kind'];
  readonly typed?: string;
  readonly quote?: string;
  readonly context: Context;
} {
  const { text, offset } = caret(marked);
  const context = contextAt(analyse(text), offset);
  return 'spot' in context
    ? {
        kind: context.kind,
        typed: text.slice(context.spot.start, context.spot.end),
        quote: context.spot.quote,
        context,
      }
    : { kind: context.kind, context };
}

const bindings = (text: string): Record<string, Binding> =>
  Object.fromEntries(analyse(text).bindings);

describe('the variables of a statement', () => {
  it('stand for a node of the kind its label names, for a node of no kind known, or for a relationship', () => {
    expect(
      bindings("MATCH (w:`acme:/widgets`)-[r:owns]-(g:Gadget {name: 'x'}), (z) RETURN w"),
    ).toEqual({
      w: { kind: 'node', label: 'acme:/widgets' },
      r: { kind: 'rel' },
      g: { kind: 'node', label: 'Gadget' },
      z: { kind: 'node', label: undefined },
    });
  });

  it('keep the kind they were bound to when a pattern names them again with none, and take the kind when a later pattern gives one', () => {
    expect(bindings('MATCH (a:A)-[r]-(b), (b:B)-[s]-(a) RETURN a')).toEqual({
      a: { kind: 'node', label: 'A' },
      r: { kind: 'rel' },
      b: { kind: 'node', label: 'B' },
      s: { kind: 'rel' },
    });
    expect(bindings('MATCH (a:A), (a) RETURN a')).toEqual({ a: { kind: 'node', label: 'A' } });
  });

  it('are the ones of the patterns, a name in backticks as it is, and none of a path, a column or an alias', () => {
    expect(bindings('MATCH p = shortestPath((`a b`:A)-[*1..3]-(c:C)) RETURN p AS q')).toEqual({
      'a b': { kind: 'node', label: 'A' },
      c: { kind: 'node', label: 'C' },
    });
    expect(bindings("CALL graph.neighbours({kind: 'a'}, {}) YIELD edge, node RETURN edge")).toEqual(
      {},
    );
  });
});

describe('the relationships of a statement', () => {
  it('know the kinds at their two ends, where the patterns give one, and know a node named by a variable that was bound before', () => {
    const { sites, text } = analyse(
      'MATCH (a:A)-[r:owns]-(g:B), (g)-[s]-(h:C), (x)-[t]-(y) RETURN a',
    );
    const of = (site: (typeof sites)[number] | undefined) =>
      site === undefined
        ? undefined
        : { left: site.left, right: site.right, text: text.slice(site.start, site.end) };

    expect(of(sites[0])).toEqual({ left: 'A', right: 'B', text: '[r:owns]' });
    expect(of(sites[1])).toEqual({ left: 'B', right: 'C', text: '[s]' });
    expect(of(sites[2])).toEqual({ left: undefined, right: undefined, text: '[t]' });
  });

  it('reach to the end of the text while their brackets are not closed', () => {
    const { sites, text } = analyse('MATCH (a:A)-[r:');
    expect(sites).toHaveLength(1);
    expect(sites[0]).toMatchObject({ left: 'A', right: undefined, end: text.length });
  });

  it('are those of one path: a node that follows a comma is not the end of the relationship before it', () => {
    const { sites } = analyse('MATCH (a:A)-[r]-(b:B), (c:C)-[s]-(d) RETURN a');
    expect(sites.map((site) => [site.left, site.right])).toEqual([
      ['A', 'B'],
      ['C', undefined],
    ]);
  });
});

describe('what the grammar expects at the caret', () => {
  it('is a kind after the colon of a node pattern, with what is typed of it', () => {
    expect(at('MATCH (n:§')).toMatchObject({ kind: 'label', typed: '', quote: 'none' });
    expect(at('MATCH (n:Wid§')).toMatchObject({ kind: 'label', typed: 'Wid', quote: 'none' });
    expect(at('MATCH (n:Wid§get) RETURN n')).toMatchObject({
      kind: 'label',
      typed: 'Widget',
      quote: 'none',
    });
    expect(at('MATCH (:§)')).toMatchObject({ kind: 'label', typed: '' });
    expect(at('MATCH (n:  §  Widget)')).toMatchObject({ kind: 'label', typed: '' });
    expect(at('MATCH (a:A)-[r]-(n:§')).toMatchObject({ kind: 'label' });
    expect(at('MATCH p = shortestPath((a:§')).toMatchObject({ kind: 'label' });
  });

  it('is a kind inside a name in backticks, closed or not, and what is typed is the name without them', () => {
    expect(at('MATCH (n:`§`)')).toMatchObject({ kind: 'label', typed: '', quote: 'inside' });
    expect(at('MATCH (n:`acme:/wi§`)')).toMatchObject({
      kind: 'label',
      typed: 'acme:/wi',
      quote: 'inside',
    });
    expect(at('MATCH (n:`acme§')).toMatchObject({
      kind: 'label',
      typed: 'acme',
      quote: 'unclosed',
    });
    expect(at('MATCH (n:`odd``na§me`)')).toMatchObject({
      kind: 'label',
      typed: 'odd``name',
      quote: 'inside',
    });
  });

  it('is the type of a relationship after the colon of its brackets, and after a bar, with the kinds at its ends the pattern gives', () => {
    expect(at('MATCH (n:Widget)-[r:§')).toMatchObject({
      kind: 'type',
      typed: '',
      context: { left: 'Widget', right: undefined },
    });
    expect(at('MATCH (w:A)-[r:§]->(m:B)')).toMatchObject({
      kind: 'type',
      context: { left: 'A', right: 'B' },
    });
    expect(at('MATCH (w:A)-[:§]-(m)')).toMatchObject({
      kind: 'type',
      context: { left: 'A', right: undefined },
    });
    expect(at('MATCH (w:A)-[r:owns|§]->(m:B)')).toMatchObject({ kind: 'type', typed: '' });
    expect(at('MATCH (w:A)-[r:owns|:§]->(m:B)')).toMatchObject({ kind: 'type', typed: '' });
    expect(at('MATCH (w:A)-[r:owns|ru§]->(m:B)')).toMatchObject({ kind: 'type', typed: 'ru' });
    expect(at('MATCH (a:A)-[r]-(g:B), (g)-[s:§]-(h:C)')).toMatchObject({
      kind: 'type',
      context: { left: 'B', right: 'C' },
    });
    expect(at('MATCH (w:A)<-[r:§]-(m)')).toMatchObject({ kind: 'type' });
  });

  it('is a property after the point of a variable, and says whether a condition is being written, and what the variable stands for', () => {
    expect(at('MATCH (n:Widget) WHERE n.§')).toMatchObject({
      kind: 'property',
      typed: '',
      context: { variable: 'n', where: true, binding: { kind: 'node', label: 'Widget' } },
    });
    expect(at('MATCH (n:Widget) RETURN n.na§')).toMatchObject({
      kind: 'property',
      typed: 'na',
      context: { variable: 'n', where: false },
    });
    expect(at('MATCH (n)-[r]-(m) RETURN r.§')).toMatchObject({
      kind: 'property',
      context: { variable: 'r', binding: { kind: 'rel' } },
    });
    expect(at('MATCH (n) RETURN x.§')).toMatchObject({
      kind: 'property',
      context: { variable: 'x', binding: undefined },
    });
    expect(at('MATCH (n) RETURN n.§name')).toMatchObject({ kind: 'property', typed: '' });
    expect(at('CALL graph.history($n) YIELD version WHERE version.§')).toMatchObject({
      kind: 'property',
      context: { variable: 'version', where: false },
    });
    expect(at('MATCH (`a b`) RETURN `a b`.§')).toMatchObject({
      kind: 'property',
      context: { variable: 'a b', binding: { kind: 'node' } },
    });
  });

  it('is a label key after `labels.` of a node, of the kind it stands for when it stands for one, and nothing after the labels of a relationship or past a key', () => {
    expect(at('MATCH (n:Widget) RETURN n.labels.§')).toMatchObject({
      kind: 'labelKey',
      typed: '',
      context: { label: 'Widget' },
    });
    expect(at('MATCH (n) WHERE n.labels.ti§')).toMatchObject({
      kind: 'labelKey',
      typed: 'ti',
      context: { label: undefined },
    });
    expect(at('MATCH (n)-[r]-(m) RETURN r.labels.§')).toEqual({
      kind: 'none',
      context: { kind: 'none' },
    });
    expect(at('MATCH (n) RETURN n.labels.tier.§').kind).toBe('none');
    expect(at('MATCH (n) RETURN n.attrs.§').kind).toBe('none');
    expect(at('MATCH (n) RETURN count(n).§').kind).toBe('none');
  });

  it('is a procedure after `CALL`, with its prefix, and after `CALL graph.`, without', () => {
    expect(at('CALL §')).toMatchObject({
      kind: 'procedure',
      typed: '',
      context: { qualified: true },
    });
    expect(at('CALL gra§')).toMatchObject({
      kind: 'procedure',
      typed: 'gra',
      context: { qualified: true },
    });
    expect(at('CALL graph.§')).toMatchObject({
      kind: 'procedure',
      typed: '',
      context: { qualified: false },
    });
    expect(at('CALL graph.hi§')).toMatchObject({
      kind: 'procedure',
      typed: 'hi',
      context: { qualified: false },
    });
    expect(at('CALL foo.§').kind).toBe('none');
    expect(at('CALL graph.history({}).§').kind).toBe('none');
  });

  it('is a facet where the catalog is given its `facet`, bare or inside the quotes, and nothing for another key', () => {
    expect(at('CALL graph.catalog({facet: §')).toMatchObject({
      kind: 'facet',
      typed: '',
      quote: 'none',
    });
    expect(at("CALL graph.catalog({facet: '§'})")).toMatchObject({
      kind: 'facet',
      typed: '',
      quote: 'inside',
    });
    expect(at("CALL graph.catalog({facet: 'edg§")).toMatchObject({
      kind: 'facet',
      typed: 'edg',
      quote: 'unclosed',
    });
    expect(at('CALL graph.catalog({facet: "§"})')).toMatchObject({
      kind: 'facet',
      quote: 'inside',
    });
    expect(at('CALL graph.catalog({kind: §').kind).toBe('none');
    expect(at("CALL graph.catalog({kind: '§'})").kind).toBe('none');
  });

  it('is a time after `AS OF`, and a duration after a time and its sign', () => {
    expect(at('AS OF §')).toMatchObject({ kind: 'time', typed: '', context: { duration: false } });
    expect(at('AS OF n§')).toMatchObject({
      kind: 'time',
      typed: 'n',
      context: { duration: false },
    });
    expect(at('AS OF now() - §')).toMatchObject({ kind: 'time', context: { duration: true } });
    expect(at('AS OF $t + du§')).toMatchObject({
      kind: 'time',
      typed: 'du',
      context: { duration: true },
    });
    expect(at('EXPLAIN AS OF §')).toMatchObject({ kind: 'time' });
    expect(at("AS OF '2026-12-01T10:00:00Z' §").kind).toBe('words');
  });

  it('is a key in the map of a node pattern, and a value after the key', () => {
    expect(at('MATCH (n {§')).toMatchObject({ kind: 'mapKey', typed: '' });
    expect(at("MATCH (n:Widget {name: 'x', sc§")).toMatchObject({ kind: 'mapKey', typed: 'sc' });
    expect(at('MATCH (n {name: §').kind).toBe('words');
    expect(at('CALL graph.history({§').kind).toBe('words');
  });

  it('is a word of the grammar, a function or a variable everywhere else, and the position says which', () => {
    expect(at('§')).toMatchObject({
      kind: 'words',
      typed: '',
      context: { position: { clause: 'start', prev: 'start' } },
    });
    expect(at('MA§')).toMatchObject({ kind: 'words', typed: 'MA' });
    expect(at('MATCH (n) §')).toMatchObject({
      kind: 'words',
      context: { position: { clause: 'match', prev: 'value' } },
    });
    expect(at('MATCH (n) RETURN n.name §')).toMatchObject({
      kind: 'words',
      context: { position: { clause: 'return', prev: 'value' } },
    });
    expect(at('MATCH (n) RETURN §')).toMatchObject({
      kind: 'words',
      context: { position: { clause: 'return', prev: 'clause' } },
    });
    expect(at('MATCH (n) WHERE n.x = 1 an§')).toMatchObject({
      kind: 'words',
      typed: 'an',
      context: { position: { clause: 'where', prev: 'value', sawOperator: true } },
    });
  });

  it('is nothing in a comment, in a string, in a number or in a parameter, wherever the caret stands in it', () => {
    for (const marked of [
      '// no§te',
      '// note§',
      '/* no§te */',
      '/* note§',
      "MATCH (n) WHERE n.x = 'a§b'",
      "MATCH (n) WHERE n.x = 'ab§",
      'MATCH (n) WHERE n.x = 12§',
      'MATCH (n) WHERE n.x = 1§2',
      'MATCH (n) WHERE n.x = $en§',
      'MATCH (n)\n// c§\nRETURN n',
    ]) {
      expect(at(marked).kind, marked).toBe('none');
    }
  });

  it('is where the statement stands after a string or a comment that the caret is just after, which is no longer in it', () => {
    expect(at("MATCH (n) WHERE n.x = 'abc'§").kind).toBe('words');
    expect(at('MATCH (n) /* c */§').kind).toBe('words');
    expect(at('MATCH (n) WHERE n.x = `abc`§').kind).toBe('words');
  });

  it('is the same on the second line of a statement as on the first, for a caret anywhere in the text', () => {
    expect(at('MATCH (a:A)\n  -[r:§')).toMatchObject({ kind: 'type', context: { left: 'A' } });
    expect(at('MATCH (n:A)\nWHERE\n  n.§')).toMatchObject({
      kind: 'property',
      context: { variable: 'n', where: true },
    });
    expect(at('MATCH (n:`two\nlines§`)')).toMatchObject({ kind: 'label', quote: 'inside' });
  });
});
