import { describe, expect, it } from 'vitest';
import { analyse } from './context';
import { formatStatement } from './format';

// This oracle admits exactly the substitutions the grammar allows. In particular a
// space cannot turn two pieces into one, or extend a line comment over the next line.
function content(text: string) {
  return analyse(text).tokens.map(({ kind, role, start, end }) => {
    const word = text.slice(start, end);
    return [kind, role, role === 'keyword' ? word.toUpperCase() : word];
  });
}

describe('Format', () => {
  it('breaks at clauses, not keywords in a kind, an alias, a key or a property', () => {
    const text =
      'match(order:Where {limit: $return})where order.labels.and = "return" and order.name is not null return order as match order by match.name desc limit 9;';
    expect(formatStatement(text)).toBe(
      'MATCH (order:Where {limit: $return})\nWHERE order.labels.and = "return"\n  AND order.name IS NOT NULL\nRETURN order AS match\nORDER BY match.name DESC\nLIMIT 9;',
    );
  });

  it('does not turn bindings into literals, modifiers or map keys of a different case', () => {
    expect(formatStatement('match (true:widgets) return true.name')).toBe(
      'MATCH (true:widgets)\nRETURN true.name',
    );
    expect(formatStatement('match (false:widgets) return false /* dot */ .name')).toBe(
      'MATCH (false:widgets)\nRETURN false /* dot */ .name',
    );
    expect(formatStatement('match (falſe:widgets) return falſe limit 1')).toBe(
      'MATCH (falſe:widgets)\nRETURN falſe\nLIMIT 1',
    );
    expect(formatStatement('match (distinct:widgets) return distinct')).toBe(
      'MATCH (distinct:widgets)\nRETURN distinct',
    );
    expect(formatStatement('match (distinct) return distinct /* alias */ as n, distinct;')).toBe(
      'MATCH (distinct)\nRETURN distinct /* alias */ AS n, distinct;',
    );
    expect(formatStatement('match (distinct) return distinct, true, false, null')).toBe(
      'MATCH (distinct)\nRETURN distinct, TRUE, FALSE, NULL',
    );
    expect(formatStatement('match (n:widgets) return count\u00a0(distinct n)')).toBe(
      'MATCH (n:widgets)\nRETURN count (DISTINCT n)',
    );
    expect(formatStatement('call graph.find({labels:{true /* key */: "x", null\n: "y"}})')).toBe(
      'CALL graph.find({labels:{true /* key */: "x", null\n: "y"}})',
    );
  });

  it('preserves path bindings before an equals sign, including after a comma or comment', () => {
    expect(formatStatement('match true = (w:widgets)-->(x) return `true`')).toBe(
      'MATCH true = (w:widgets)-->(x)\nRETURN `true`',
    );
    expect(formatStatement('match null = (a)-->(b), false /* path */ = (b)-->(c) return *')).toBe(
      'MATCH null = (a)-->(b), false /* path */ = (b)-->(c)\nRETURN *',
    );
  });

  it('only treats the first DISTINCT as a modifier', () => {
    expect(formatStatement('match (distinct:widgets) return distinct distinct.name')).toBe(
      'MATCH (distinct:widgets)\nRETURN DISTINCT distinct.name',
    );
  });

  it('keeps a line comment intact and a multiword keyword together', () => {
    const text =
      'as of now() // then\r\n  call graph.history($root, $from, $to) yield version where version.name starts with $p return version';
    expect(formatStatement(text)).toBe(
      'AS OF now() // then\nCALL graph.history($root, $from, $to)\nYIELD version\nWHERE version.name STARTS WITH $p\nRETURN version',
    );
  });

  it('is idempotent and preserves every token except keyword case across whitespace, names, comments and unfinished edits', () => {
    const names = ['match', 'and', 'Order', '`w``here`', '名', '𐐀'];
    const gaps = [' ', '  ', '\t', '\n', '\r\n  ', ' /* where\nand */ ', ' // return\n   '];
    const tails = [
      'return x as limit order by x.name asc limit $limit;',
      'return `open  ',
      'return "xyz  ',
      'return x /* open\n  ',
      'return x; match (y) return y',
    ];
    for (const name of names) {
      for (const gap of gaps) {
        for (const tail of tails) {
          const text = [
            `match (${name}:Order)-[:return]->(x)`,
            `where ${name}.name = 'It\\'s not AND'`,
            'and x.attrs.`return` in [1.0, 4e-2]',
            tail,
          ].join(gap);
          const result = formatStatement(text);
          expect(formatStatement(result), text).toBe(result);
          expect(content(result), text).toEqual(content(text));
        }
      }
    }
  });
});
