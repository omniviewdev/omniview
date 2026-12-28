import { describe, expect, it } from 'vitest';
import { problemFor } from './problems';

const kinds = [
  { name: 'Widget', token: 'acme:/wid`gets' },
  { name: 'Widget', token: 'acme:/more' },
];

describe('Problems', () => {
  it('keeps the provider’s code-point column but takes the caret to the UTF-16 offset in the original draft', () => {
    const text = 'MATCH (w)\r\nRETURN "𐐀", w.nme';
    const diagnostic = {
      code: 'UNKNOWN_PROPERTY',
      line: 2,
      column: 15,
      endLine: 2,
      endColumn: 18,
      message: 'nme',
    };
    expect(problemFor(text, diagnostic, kinds)).toEqual({
      code: 'UNKNOWN_PROPERTY',
      line: 2,
      column: 15,
      offset: text.indexOf('nme'),
      fixes: [],
    });
  });

  it('offers each token for a display name, never auto-chooses, and replaces only the kind labels', () => {
    const text = 'MATCH (𐐀:Widget)-[:Widget]-(b:Widget) RETURN "Widget"';
    const problem = problemFor(text, null, kinds);
    expect(problem).toMatchObject({
      code: 'Kind token',
      line: 1,
      column: 10,
      offset: text.indexOf('Widget'),
    });
    expect(problem?.fixes.map((fix) => fix.apply())).toEqual([
      'MATCH (𐐀:`acme:/more`)-[:Widget]-(b:`acme:/more`) RETURN "Widget"',
      'MATCH (𐐀:`acme:/wid``gets`)-[:Widget]-(b:`acme:/wid``gets`) RETURN "Widget"',
    ]);
    expect(problemFor('MATCH (w:`acme:/more`) RETURN w', null, kinds)).toBeUndefined();
  });

  it('reads and rewrites only the part it is given of a draft that holds several statements', () => {
    const text = 'MATCH (a:Widget) RETURN a;\nMATCH (b:Widget) RETURN b';
    const second = { start: text.indexOf(';') + 1, end: text.length };
    const problem = problemFor(text, null, kinds, second);

    expect(problem).toMatchObject({
      code: 'Kind token',
      line: 2,
      offset: text.lastIndexOf('Widget'),
    });
    expect(problem?.fixes.map((fix) => fix.apply())).toEqual([
      'MATCH (a:Widget) RETURN a;\nMATCH (b:`acme:/more`) RETURN b',
      'MATCH (a:Widget) RETURN a;\nMATCH (b:`acme:/wid``gets`) RETURN b',
    ]);
    expect(problemFor(text, null, kinds, { start: 0, end: text.indexOf(';') })?.offset).toBe(
      text.indexOf('Widget'),
    );
  });

  it('mends a refusal inside the part it is given, and not the draft', () => {
    const text = 'MATCH (a) RETURN a;\nMATCH (n) RETURN n';
    const part = { start: text.indexOf(';') + 1, end: text.length };
    const problem = problemFor(
      text,
      { code: 'NO_ANCHOR', line: 2, column: 1, message: 'm' },
      kinds,
      part,
    );

    expect(problem?.fixes.map((fix) => fix.apply())).toEqual([
      'MATCH (a) RETURN a;\nMATCH (n) RETURN n\nLIMIT 25',
    ]);
  });

  it('gives a refusal priority over a kind hint', () => {
    const text = 'MATCH (w:Widget) WHERE w.name = $a OR w.name = $b RETURN w';
    const fault = {
      line: 1,
      column: text.indexOf('OR') + 1,
      code: 'UNSUPPORTED_OR',
      message: 'OR',
    };
    const problem = problemFor(text, fault, kinds);
    expect(problem?.code).toBe('UNSUPPORTED_OR');
    expect(problem?.fixes.map((fix) => fix.apply())).toEqual([
      'MATCH (w:Widget) WHERE w.name IN [$a, $b] RETURN w',
    ]);
  });
});
