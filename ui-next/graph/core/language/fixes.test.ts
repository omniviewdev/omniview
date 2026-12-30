import { describe, expect, it } from 'vitest';
import { fixOf } from './fixes';

const rewrite = (text: string) => fixOf(text, 'UNSUPPORTED_OR', text.indexOf(' OR ') + 1);

describe('quick fixes for a refusal', () => {
  it('adds the example limit before a terminator and trailing comments, never inside them', () => {
    expect(fixOf('MATCH (limit) RETURN limit; // note', 'NO_ANCHOR', 0)).toBe(
      'MATCH (limit) RETURN limit LIMIT 25; // note',
    );
    expect(fixOf('MATCH (w)\nRETURN w // LIMIT', 'NO_ANCHOR', 0)).toBe(
      'MATCH (w)\nRETURN w\nLIMIT 25 // LIMIT',
    );
    expect(fixOf('MATCH (w) RETURN w LIMIT $n', 'NO_ANCHOR', 0)).toBeUndefined();
    expect(
      fixOf('MATCH p = shortestPath((a)-[*..3]-(b)) RETURN p', 'NO_ANCHOR', 23),
    ).toBeUndefined();
    expect(fixOf('MATCH (w) RETURN w; MATCH (g) RETURN g', 'NO_ANCHOR', 0)).toBeUndefined();
  });

  it('replaces only equalities on the same property, including a chain and escaped names', () => {
    expect(rewrite("MATCH (w) WHERE w.name = 'a' OR w.name = 'b' or w.name = $name RETURN w")).toBe(
      "MATCH (w) WHERE w.name IN ['a', 'b', $name] RETURN w",
    );
    expect(
      rewrite(
        'MATCH (w) WHERE (w.attrs.`a b` = 2 OR w.attrs.`a b` = 3) AND w.name = "OR" RETURN w',
      ),
    ).toBe('MATCH (w) WHERE (w.attrs.`a b` IN [2, 3]) AND w.name = "OR" RETURN w');
    expect(
      rewrite('CALL graph.catalog({}) YIELD kind WHERE kind = $a OR kind = $b RETURN kind'),
    ).toBe('CALL graph.catalog({}) YIELD kind WHERE kind IN [$a, $b] RETURN kind');
  });

  it.each([
    'w.name = 1 OR w.scope = 2',
    'w.name = 1 XOR w.name = 2',
    'w.name <> 1 OR w.name = 2',
    'w.name = 1 OR w.name = 2 AND w.scope = 3',
    'w.name = 1 AND w.scope = 2 OR w.scope = 3',
    'w.name = 1 OR w.name = w.scope',
    'w.name = 1 /* keep */ OR w.name = 2',
    'w.name = 1 OR w.name =',
    'w.attrs.`a.b` = 1 OR w.attrs.a.b = 2',
    'w.name = 1 OR w.name = 2 OR w.scope = 3',
  ])('never guesses the meaning or discards a comment: %s', (where) => {
    expect(rewrite(`MATCH (w) WHERE ${where} RETURN w`)).toBeUndefined();
  });

  it('requires both the code and the OR at the fault, not a word found elsewhere', () => {
    const text = 'MATCH (w) WHERE w.name = "X OR Y" OR w.name = "X" RETURN w';
    expect(rewrite(text)).toBeUndefined();
    expect(fixOf(text, 'UNKNOWN_PROPERTY', text.lastIndexOf('OR'))).toBeUndefined();
    expect(fixOf(text, 'UNSUPPORTED_OR', text.lastIndexOf('OR'))).toBe(
      'MATCH (w) WHERE w.name IN ["X OR Y", "X"] RETURN w',
    );
  });
});
