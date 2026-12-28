import { describe, expect, it } from 'vitest';
import { catalogOf, recording } from '../../testing';
import { hoverOf, signatureOf } from './help';

const help = {
  kindName: (name: string) => (name === 'widgets' ? 'Widget' : 'Sprocket'),
  catalog: catalogOf(),
  recording: recording(),
  joins: [
    { type: 'owns', from: 'widgets', to: 'sprockets', count: 2, exact: true, inverse: false },
    { type: 'owns', from: 'widgets', to: 'sprockets', count: 3, exact: false, inverse: true },
  ],
};

const at = (marked: string) => ({ text: marked.replace('§', ''), offset: marked.indexOf('§') });

describe('hover at the token, not the spelling', () => {
  it('names the kind, count and state over the entire quoted token', () => {
    const ask = at('MATCH (w:`wid§gets`) RETURN w');
    const hover = hoverOf(help, ask);
    expect(hover?.lines).toEqual(['Widget · 12 · Recording']);
    expect(ask.text.slice(hover?.start, hover?.end)).toBe('`widgets`');
  });

  it('shows the relationship total and the pairs, combining senses without turning a lower bound into an exact count', () => {
    expect(hoverOf(help, at('MATCH (w)-[:o§wns]->(g) RETURN w'))?.lines).toEqual([
      'Owns · 9',
      'Widget — Sprocket · 5+',
    ]);
  });

  it('tells node predicates apart from return-only and edge properties', () => {
    expect(hoverOf(help, at('MATCH (w) RETURN w.§name'))?.lines).toEqual(['name · Testable']);
    expect(hoverOf(help, at('MATCH (w) RETURN w.valid_§from'))?.lines).toEqual([
      'valid_from · Return only',
    ]);
    expect(hoverOf(help, at("MATCH (w) WHERE 'tag:abc' IN w.ke§ys RETURN w"))?.lines).toEqual([
      'keys · Testable (IN)',
    ]);
    expect(
      hoverOf(
        help,
        at('CALL graph.history($n) YIELD version WHERE version.valid_§from IS NOT NULL'),
      )?.lines,
    ).toEqual(['valid_from · Testable']);
    expect(hoverOf(help, at('MATCH (w)-[r]-(g) RETURN r.or§igin'))?.lines).toEqual([
      'origin · Return only',
    ]);
    expect(hoverOf(help, at('MATCH (w)-[r]-(g) RETURN r.n§ame'))).toBeUndefined();
    expect(hoverOf(help, at('MATCH (w) RETURN w.attrs.n§ame'))).toBeUndefined();
  });

  it('reads aliased columns through comments without losing their type', () => {
    expect(
      hoverOf(help, at('CALL graph.neighbours($roots) YIELD edge AS e RETURN e.or§igin'))?.lines,
    ).toEqual(['origin · Return only']);
    expect(
      hoverOf(
        help,
        at(
          'CALL graph.neighbours($roots) YIELD edge /* a */ AS /* b */ `e` WHERE e /* c */ . /* d */ or§igin IS NOT NULL',
        ),
      )?.lines,
    ).toEqual(['origin · Testable']);
    expect(
      hoverOf(help, at('CALL graph.neighbours($roots) YIELD node AS edge RETURN edge.na§me'))
        ?.lines,
    ).toEqual(['name · Testable']);
  });

  it('recognizes functions and graph procedures but ignores comments, strings and unrelated procedure prefixes', () => {
    expect(hoverOf(help, at('MATCH (w) RETURN ele§mentId(w)'))?.lines).toEqual(['elementId(n)']);
    expect(hoverOf(help, at('CALL graph.his§tory($n)'))?.lines).toEqual([
      'graph.history(node, from, to)',
      'YIELD version',
    ]);
    for (const text of [
      'MATCH (w) RETURN "ele§mentId(w)"',
      '// CALL graph.hist§ory(',
      'CALL other.hist§ory()',
      'MATCH (c§ount) RETURN count',
    ]) {
      expect(hoverOf(help, at(text))).toBeUndefined();
    }
  });
});

describe('signature help', () => {
  it('names the parameter and results of a find call', () => {
    const text = 'CALL graph.find(';
    expect(signatureOf({ text, offset: text.length })).toMatchObject({
      label: 'graph.find(options)',
      parameters: ['options'],
      detail: 'YIELD node, removed',
    });
  });

  it('tracks only procedure commas, not those in maps, lists, strings, comments or nested expressions', () => {
    expect(signatureOf(at('CALL graph.history(§)'))).toEqual({
      label: 'graph.history(node, from, to)',
      parameters: ['node', 'from', 'to'],
      activeParameter: 0,
      detail: 'YIELD version',
    });
    expect(
      signatureOf(
        at(
          "call graph.changes(\n[{name: 'x,y', kind: $type}, $root], /* , */ {depth: 1, more: [1, 2]}, now() - duration('PT1H')§, now())",
        ),
      ),
    ).toMatchObject({
      parameters: ['roots', 'options', 'from', 'to'],
      activeParameter: 2,
      detail: 'YIELD entity, kind, at, before, after, edge',
    });
  });

  it('names the columns of the catalog facet including its optional sense', () => {
    expect(signatureOf(at("CALL graph.catalog({facet: 'edgeTypes', sense: true}§)"))?.detail).toBe(
      'YIELD type, src_kind, dst_kind, count, exact, inverse',
    );
    expect(
      signatureOf(
        at("CALL graph.catalog({facet /* a */ : /* b */ 'edgeTypes', sense: /* c */ true}§)"),
      )?.detail,
    ).toBe('YIELD type, src_kind, dst_kind, count, exact, inverse');
    expect(signatureOf(at("CALL graph.catalog({facet: 'labelKeys'}§)"))?.detail).toBe(
      'YIELD kind, label, count, exact',
    );
    expect(signatureOf(at('CALL graph.catalog(§)'))?.detail).toBe(
      'YIELD kind, scope, live, exact, covered, covered_since, last_batch_at, last_session',
    );
  });

  it.each([
    'CALL graph.history()§',
    'CALL graph.history($n) YIELD version WHERE (§',
    'MATCH (x) RETURN graph.history(§',
    'CALL other.history(§',
    'CALL graph.noSuch(§',
    '// CALL graph.history(§',
    "RETURN 'CALL graph.history(§",
  ])('stays closed outside a known procedure: %s', (marked) => {
    expect(signatureOf(at(marked))).toBeUndefined();
  });
});
