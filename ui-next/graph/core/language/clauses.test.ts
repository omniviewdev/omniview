import { describe, expect, it } from 'vitest';
import { asOfOf, limitOf } from './clauses';

// The clauses the page points at, found as the language reads a statement: where each is, as offsets into the text, and what it says as it is written.

/** The text a span covers: what an editor selects for it. */
const covered = (
  text: string,
  span: { readonly start: number; readonly end: number } | undefined,
): string | undefined => (span === undefined ? undefined : text.slice(span.start, span.end));

describe('the LIMIT of a statement', () => {
  it('is the keyword and its number, where they are in the text, and says them as they are written', () => {
    const text = 'MATCH (n) RETURN n LIMIT 50';

    expect(limitOf(text)).toEqual({ start: 19, end: 27, text: 'LIMIT 50' });
    expect(covered(text, limitOf(text))).toBe('LIMIT 50');
  });

  it('is read in any case, past any space and line break, and says one space between its words', () => {
    const text = 'MATCH (n)\nRETURN n\nORDER BY n.name\nlimit\n   $count';

    expect(covered(text, limitOf(text))).toBe('limit\n   $count');
    expect(limitOf(text)?.text).toBe('limit $count');
  });

  it('is the one after a call, and after an order', () => {
    expect(
      limitOf("CALL graph.catalog({facet: 'edgeTypes'}) YIELD type RETURN type LIMIT 3")?.text,
    ).toBe('LIMIT 3');
    expect(
      limitOf('MATCH (n:`acme:/widgets`) RETURN n.name AS name ORDER BY name DESC LIMIT 7')?.text,
    ).toBe('LIMIT 7');
  });

  it('is none for a statement that has none', () => {
    expect(limitOf('MATCH (n) RETURN n')).toBeUndefined();
    expect(limitOf('')).toBeUndefined();
  });

  it('is none while the clause has no number or parameter yet, as it stands while it is being typed', () => {
    expect(limitOf('MATCH (n) RETURN n LIMIT')).toBeUndefined();
    expect(limitOf('MATCH (n) RETURN n LIMIT n')).toBeUndefined();
  });

  it('is never a word in a string, in a comment or in a name in backticks, and never a name the grammar reads as one', () => {
    expect(limitOf("MATCH (n) WHERE n.name = 'LIMIT 5' RETURN n")).toBeUndefined();
    expect(limitOf('MATCH (n) RETURN n // LIMIT 5')).toBeUndefined();
    expect(limitOf('MATCH (n) RETURN n /* LIMIT 5 */')).toBeUndefined();
    expect(limitOf('MATCH (n:`LIMIT`) RETURN n')).toBeUndefined();
    expect(limitOf('MATCH (limit) RETURN limit')).toBeUndefined();
  });

  it('is the real one when a comment stands between its words', () => {
    const text = 'MATCH (n) RETURN n LIMIT /* at most */ 5';

    expect(covered(text, limitOf(text))).toBe('LIMIT /* at most */ 5');
    expect(limitOf(text)?.text).toBe('LIMIT 5');
  });
});

describe('the AS OF of a statement', () => {
  it('is the clause and the time written out, which it gives without its quotes', () => {
    const text = "AS OF '2026-12-01T10:00:00Z' MATCH (n) RETURN n";

    expect(asOfOf(text)).toEqual({
      start: 0,
      end: 28,
      text: "AS OF '2026-12-01T10:00:00Z'",
      operand: "'2026-12-01T10:00:00Z'",
      literal: '2026-12-01T10:00:00Z',
    });
    expect(covered(text, asOfOf(text))).toBe("AS OF '2026-12-01T10:00:00Z'");
  });

  it('is read in any case, after an EXPLAIN, with the time in either kind of quote', () => {
    expect(asOfOf('explain as of "2026-12-01T10:00:00Z" match (n) return n')?.literal).toBe(
      '2026-12-01T10:00:00Z',
    );
  });

  it('names a parameter or a call by what is written, which is no time written out', () => {
    expect(asOfOf('AS OF $at MATCH (n) RETURN n')).toMatchObject({
      operand: '$at',
      literal: undefined,
    });
    expect(asOfOf('AS OF now() MATCH (n) RETURN n')).toMatchObject({
      operand: 'now()',
      literal: undefined,
    });
    expect(asOfOf("AS OF now() - duration('PT1H') MATCH (n) RETURN n")).toMatchObject({
      text: "AS OF now() - duration('PT1H')",
      operand: "now() - duration('PT1H')",
      literal: undefined,
    });
  });

  it('goes over a CALL as it goes over a MATCH', () => {
    expect(
      asOfOf(
        "AS OF '2026-12-01T10:00:00Z' CALL graph.catalog({facet: 'populations'}) YIELD name RETURN name",
      )?.literal,
    ).toBe('2026-12-01T10:00:00Z');
  });

  it('is none for a statement that has none, whatever else it says', () => {
    expect(asOfOf('MATCH (n) RETURN n')).toBeUndefined();
    expect(asOfOf('MATCH (n) RETURN n.name AS name')).toBeUndefined();
    expect(asOfOf("MATCH (n) WHERE n.name = 'AS OF 2026' RETURN n")).toBeUndefined();
    expect(asOfOf('// AS OF now()\nMATCH (n) RETURN n')).toBeUndefined();
  });

  it('is none while the clause names nothing yet, as it stands while it is being typed', () => {
    expect(asOfOf('AS')).toBeUndefined();
    expect(asOfOf('AS OF')).toBeUndefined();
    expect(asOfOf('AS OF ')).toBeUndefined();
  });

  it('gives no time written out for a string that is never closed', () => {
    expect(asOfOf("AS OF '2026-12-01")?.literal).toBeUndefined();
  });
});
