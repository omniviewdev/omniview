import type { EditorSyntaxRole } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import { labelsIn, tokensOf } from '../names';
import { analyse } from './context';
import type { Role } from './grammar';
import { lex } from './lexer';
import { COLOUR_OF, STATEMENT_TOKENIZER, TOKEN_OF, type LineState } from './tokenizer';

// How the editor reads a statement: each piece with what the grammar makes of it. A piece is shown as `text/what`: kw a keyword, fn a function, proc a procedure, type the name of a kind or of a type of relationship (the label after a colon), var a variable, an
// alias or a column, prop a property after a point, key the key of a map, param a parameter, str a string, num a number, com a comment, op an operator or a bracket. A word that is a keyword only where the grammar expects one is read as a name elsewhere.

const SHORT: Readonly<Record<string, string>> = {
  keyword: 'kw',
  function: 'fn',
  procedure: 'proc',
  type: 'type',
  variable: 'var',
  property: 'prop',
  key: 'key',
  parameter: 'param',
  string: 'str',
  number: 'num',
  comment: 'com',
  operator: 'op',
};
const TOKEN_ROLE: Readonly<Record<string, Role>> = Object.fromEntries(
  Object.entries(TOKEN_OF).map(([role, token]) => [token, role as Role]),
);

/** A statement as the editor reads it, a line at a time from the state the line before left: the pieces of each line, the lines apart by ⏎. */
function read(text: string): string {
  let state: LineState = STATEMENT_TOKENIZER.start;
  const lines: string[] = [];
  for (const line of text.split('\n')) {
    const found = STATEMENT_TOKENIZER.tokenize(line, state);
    state = found.end;
    lines.push(
      found.tokens
        .map((token) => `${line.slice(token.start, token.end)}/${SHORT[token.token] ?? '?'}`)
        .join(' '),
    );
  }

  return lines.join(' ⏎ ');
}

describe('the example statements of the language', () => {
  const EXAMPLES: ReadonlyArray<readonly [statement: string, read: string]> = [
    [
      'MATCH (w:`acme:/widgets`) RETURN w LIMIT 25',
      'MATCH/kw (/op w/var :/op `acme:/widgets`/type )/op RETURN/kw w/var LIMIT/kw 25/num',
    ],
    [
      "MATCH (w:`acme:/widgets`) WHERE w.labels.tier = 'web' RETURN w.name, w.labels.tier",
      "MATCH/kw (/op w/var :/op `acme:/widgets`/type )/op WHERE/kw w/var ./op labels/prop ./op tier/prop =/op 'web'/str RETURN/kw w/var ./op name/prop ,/op w/var ./op labels/prop ./op tier/prop",
    ],
    [
      'MATCH (w:`acme:/widgets`)-[r:owns]-(g:`acme:/gadgets`) RETURN w, r, g LIMIT 50',
      'MATCH/kw (/op w/var :/op `acme:/widgets`/type )/op -/op [/op r/var :/op owns/type ]/op -/op (/op g/var :/op `acme:/gadgets`/type )/op RETURN/kw w/var ,/op r/var ,/op g/var LIMIT/kw 50/num',
    ],
    [
      "AS OF '2026-12-01T10:00:00Z' MATCH (w:`acme:/widgets`) RETURN w.name",
      "AS/kw OF/kw '2026-12-01T10:00:00Z'/str MATCH/kw (/op w/var :/op `acme:/widgets`/type )/op RETURN/kw w/var ./op name/prop",
    ],
    [
      "MATCH (a:`acme:/widgets` {name: 'w1'})-[*1..3]->(b) RETURN DISTINCT b",
      "MATCH/kw (/op a/var :/op `acme:/widgets`/type {/op name/key :/op 'w1'/str }/op )/op -/op [/op */op 1/num ../op 3/num ]/op ->/op (/op b/var )/op RETURN/kw DISTINCT/kw b/var",
    ],
    [
      "MATCH p = shortestPath((a:`acme:/widgets` {name: 'w1'})-[*1..4]-(b:`acme:/gadgets` {name: 'g7'})) RETURN p",
      "MATCH/kw p/var =/op shortestPath/fn (/op (/op a/var :/op `acme:/widgets`/type {/op name/key :/op 'w1'/str }/op )/op -/op [/op */op 1/num ../op 4/num ]/op -/op (/op b/var :/op `acme:/gadgets`/type {/op name/key :/op 'g7'/str }/op )/op )/op RETURN/kw p/var",
    ],
    [
      'MATCH (g:`acme:/gadgets`) RETURN count(g)',
      'MATCH/kw (/op g/var :/op `acme:/gadgets`/type )/op RETURN/kw count/fn (/op g/var )/op',
    ],
    [
      "CALL graph.catalog({facet: 'edgeTypes'}) YIELD type, src_kind, dst_kind, count RETURN type, src_kind, dst_kind, count",
      "CALL/kw graph/proc ./op catalog/proc (/op {/op facet/key :/op 'edgeTypes'/str }/op )/op YIELD/kw type/var ,/op src_kind/var ,/op dst_kind/var ,/op count/var RETURN/kw type/var ,/op src_kind/var ,/op dst_kind/var ,/op count/var",
    ],
  ];

  it.each(EXAMPLES)('reads %s', (statement, expected) => {
    expect(read(statement)).toBe(expected);
  });
});

describe('a word that is a keyword only where the grammar expects one', () => {
  it('is a name where it names a kind, a variable, a property, a key, an alias or a column', () => {
    expect(read('MATCH (match:Order) RETURN match')).toBe(
      'MATCH/kw (/op match/var :/op Order/type )/op RETURN/kw match/var',
    );
    expect(read('MATCH (n:Limit) RETURN n.limit, n.order, n.as, n.in')).toBe(
      'MATCH/kw (/op n/var :/op Limit/type )/op RETURN/kw n/var ./op limit/prop ,/op n/var ./op order/prop ,/op n/var ./op as/prop ,/op n/var ./op in/prop',
    );
    expect(read('MATCH (n {limit: 3, return: 4})-[order:and|:Index]-(m:Node) RETURN n')).toBe(
      'MATCH/kw (/op n/var {/op limit/key :/op 3/num ,/op return/key :/op 4/num }/op )/op -/op [/op order/var :/op and/type |/op :/op Index/type ]/op -/op (/op m/var :/op Node/type )/op RETURN/kw n/var',
    );
    expect(read('MATCH (n) RETURN n.name AS order, n.scope AS of ORDER BY order')).toBe(
      'MATCH/kw (/op n/var )/op RETURN/kw n/var ./op name/prop AS/kw order/var ,/op n/var ./op scope/prop AS/kw of/var ORDER/kw BY/kw order/var',
    );
    expect(
      read("CALL graph.history({kind: 'a'}, $from, $to) YIELD version AS where RETURN where"),
    ).toBe(
      "CALL/kw graph/proc ./op history/proc (/op {/op kind/key :/op 'a'/str }/op ,/op $from/param ,/op $to/param )/op YIELD/kw version/var AS/kw where/var RETURN/kw where/var",
    );
  });

  it('is a keyword at the start of a statement, in any case, and after the clause it follows', () => {
    expect(read('match (n) return n limit 5')).toBe(
      'match/kw (/op n/var )/op return/kw n/var limit/kw 5/num',
    );
    expect(read('Explain As Of $t Match (n) Return n')).toBe(
      'Explain/kw As/kw Of/kw $t/param Match/kw (/op n/var )/op Return/kw n/var',
    );
  });

  it('is a name where the keyword is not what the grammar expects after what stands before it', () => {
    expect(read('MATCH (n) RETURN n match')).toBe(
      'MATCH/kw (/op n/var )/op RETURN/kw n/var match/var',
    );
    expect(read('MATCH (n) RETURN explain, order, limit, where')).toBe(
      'MATCH/kw (/op n/var )/op RETURN/kw explain/var ,/op order/var ,/op limit/var ,/op where/var',
    );
    expect(read('MATCH (n) WHERE n.name = limit AND true RETURN n')).toBe(
      'MATCH/kw (/op n/var )/op WHERE/kw n/var ./op name/prop =/op limit/var AND/kw true/kw RETURN/kw n/var',
    );
    expect(read('MATCH (n) RETURN n LIMIT 5 RETURN')).toBe(
      'MATCH/kw (/op n/var )/op RETURN/kw n/var LIMIT/kw 5/num RETURN/var',
    );
  });

  it('is a keyword for the operators of a condition, and the words that follow them', () => {
    expect(
      read(
        "MATCH (n) WHERE n.name STARTS WITH 'a' AND n.x IN [1, 2] AND n.y IS NULL AND n.z IS NOT NULL AND n.w <> null RETURN n",
      ),
    ).toBe(
      "MATCH/kw (/op n/var )/op WHERE/kw n/var ./op name/prop STARTS/kw WITH/kw 'a'/str AND/kw n/var ./op x/prop IN/kw [/op 1/num ,/op 2/num ]/op AND/kw n/var ./op y/prop IS/kw NULL/kw AND/kw n/var ./op z/prop IS/kw NOT/kw NULL/kw AND/kw n/var ./op w/prop <>/op null/kw RETURN/kw n/var",
    );
    expect(read('MATCH (n) WHERE (n.a = 1 AND n.b = true) AND n.c = false RETURN n')).toBe(
      'MATCH/kw (/op n/var )/op WHERE/kw (/op n/var ./op a/prop =/op 1/num AND/kw n/var ./op b/prop =/op true/kw )/op AND/kw n/var ./op c/prop =/op false/kw RETURN/kw n/var',
    );
    expect(read('MATCH (n) WHERE n.name IN RETURN n')).toBe(
      'MATCH/kw (/op n/var )/op WHERE/kw n/var ./op name/prop IN/kw RETURN/var n/var',
    );
  });

  it('is a keyword for ORDER BY, ASC and DESC, DISTINCT in a return and in a call, and AS after an item', () => {
    expect(
      read(
        'MATCH (n) RETURN DISTINCT n.name AS name, count(DISTINCT n) ORDER BY n.name ASC, name DESC LIMIT $n',
      ),
    ).toBe(
      'MATCH/kw (/op n/var )/op RETURN/kw DISTINCT/kw n/var ./op name/prop AS/kw name/var ,/op count/fn (/op DISTINCT/kw n/var )/op ORDER/kw BY/kw n/var ./op name/prop ASC/kw ,/op name/var DESC/kw LIMIT/kw $n/param',
    );
    expect(read('MATCH (n) RETURN n.distinct, n DISTINCT')).toBe(
      'MATCH/kw (/op n/var )/op RETURN/kw n/var ./op distinct/prop ,/op n/var DISTINCT/var',
    );
  });

  it('is read the same after an `AS OF` time that is a function of a duration, and after a `;` the statement starts again', () => {
    expect(read("AS OF now() - duration('PT1H') MATCH (n) RETURN n; MATCH (m) RETURN m")).toBe(
      "AS/kw OF/kw now/fn (/op )/op -/op duration/fn (/op 'PT1H'/str )/op MATCH/kw (/op n/var )/op RETURN/kw n/var ;/op MATCH/kw (/op m/var )/op RETURN/kw m/var",
    );
    expect(read('MATCH (n) RETURN n AS of')).toBe(
      'MATCH/kw (/op n/var )/op RETURN/kw n/var AS/kw of/var',
    );
  });

  it('is a name for a word the call expects as a procedure, and for a column of a yield, which is no function even when it is called one', () => {
    expect(
      read(
        "CALL graph.traverse({kind: 'a', scope: $s, name: 'b'}, {depth: 2}) YIELD node, depth RETURN node.name",
      ),
    ).toBe(
      "CALL/kw graph/proc ./op traverse/proc (/op {/op kind/key :/op 'a'/str ,/op scope/key :/op $s/param ,/op name/key :/op 'b'/str }/op ,/op {/op depth/key :/op 2/num }/op )/op YIELD/kw node/var ,/op depth/var RETURN/kw node/var ./op name/prop",
    );
    expect(
      read(
        "CALL graph.catalog({facet: 'labelKeys'}) YIELD kind, label, count WHERE count > 1 RETURN kind",
      ),
    ).toBe(
      "CALL/kw graph/proc ./op catalog/proc (/op {/op facet/key :/op 'labelKeys'/str }/op )/op YIELD/kw kind/var ,/op label/var ,/op count/var WHERE/kw count/var >/op 1/num RETURN/kw kind/var",
    );
  });
});

describe('a function', () => {
  it('is a word the language has as one and a bracket follows, even past a space, and is a variable when no bracket follows or when the language has none', () => {
    expect(read('MATCH (n)-[r]-(m) RETURN type(r), count (n), foo(x), length, labels')).toBe(
      'MATCH/kw (/op n/var )/op -/op [/op r/var ]/op -/op (/op m/var )/op RETURN/kw type/fn (/op r/var )/op ,/op count/fn (/op n/var )/op ,/op foo/var (/op x/var )/op ,/op length/var ,/op labels/var',
    );
  });
});

describe('a piece the statement is read past', () => {
  it('is plain text when no part of the language says what it is, and leaves the statement where it was', () => {
    expect(read('MATCH (n) # RETURN n')).toBe('MATCH/kw (/op n/var )/op RETURN/kw n/var');
    expect(read('MATCH (n) ? WHERE ‘x’')).toBe('MATCH/kw (/op n/var )/op WHERE/kw x/var');
  });

  it('is a word that is no keyword when a bracket was not closed, which it cannot be: the statement is not one yet', () => {
    expect(read('MATCH (n:Widget RETURN n')).toBe(
      'MATCH/kw (/op n/var :/op Widget/type RETURN/var n/var',
    );
  });

  it('is a string, a name or a comment that goes on to the next line, as what it was', () => {
    expect(read("MATCH (n:`odd``na\nme`) RETURN 'str\ning', n.`a b` AS `c d`")).toBe(
      "MATCH/kw (/op n/var :/op `odd``na/type ⏎ me`/type )/op RETURN/kw 'str/str ⏎ ing'/str ,/op n/var ./op `a b`/prop AS/kw `c d`/var",
    );
    expect(read('MATCH (n) // note\nRETURN n /* open\nstill\nend */ LIMIT 1')).toBe(
      'MATCH/kw (/op n/var )/op // note/com ⏎ RETURN/kw n/var /* open/com ⏎ still/com ⏎ end *//com LIMIT/kw 1/num',
    );
  });
});

describe('the lines of a statement read one at a time', () => {
  const STATEMENTS = [
    "MATCH (w:`acme:/widgets`)\n  WHERE w.name = 'a' // the one\n  RETURN w.name AS name,\n         count(w)\n  ORDER BY name\n  LIMIT 5",
    "AS OF /* then */ '2026-12-01T10:00:00Z'\nMATCH (a:`odd\nname` {name: 'x\ny'})\n-[*1..3]->\n(b) RETURN DISTINCT b",
    "CALL graph.neighbours({kind: $k,\n name: 'k'}, {depth: 1})\nYIELD edge,\n node WHERE node.name = 'z'\nRETURN edge;\nMATCH (m) RETURN m",
  ];

  /** The pieces of a statement as the whole text is read, cut at the line breaks the editor cuts at, with the role of each. */
  function whole(text: string): string[] {
    return analyse(text)
      .tokens.flatMap((token) =>
        text
          .slice(token.start, token.end)
          .split('\n')
          .filter((segment) => segment !== '')
          .map((segment) => `${token.role}:${segment}`),
      )
      .filter((piece) => !piece.startsWith('plain:'));
  }

  function byLines(text: string): string[] {
    let state: LineState = STATEMENT_TOKENIZER.start;
    const pieces: string[] = [];
    for (const line of text.split('\n')) {
      const found = STATEMENT_TOKENIZER.tokenize(line, state);
      state = found.end;
      pieces.push(
        ...found.tokens.map(
          (token) => `${TOKEN_ROLE[token.token]}:${line.slice(token.start, token.end)}`,
        ),
      );
    }

    return pieces;
  }

  it.each(STATEMENTS)('is what the whole text is read as, for %j', (text) => {
    expect(byLines(text)).toEqual(whole(text));
  });

  it('leaves the same state when what it left before is the same, so that the editor stops reading lines where an edit changed none', () => {
    const [first] = STATEMENTS;
    const lines = (first ?? '').split('\n');
    const states = (list: readonly string[]): LineState[] => {
      let state: LineState = STATEMENT_TOKENIZER.start;
      return list.map((line) => {
        state = STATEMENT_TOKENIZER.tokenize(line, state).end;
        return state;
      });
    };

    const before = states(lines);
    const after = states(
      lines.map((line, index) => (index === 1 ? line.replace("'a'", "'b'") : line)),
    );
    expect(
      before.map((state, index) => STATEMENT_TOKENIZER.same?.(state, after[index] ?? state)),
    ).toEqual(before.map(() => true));
    expect(STATEMENT_TOKENIZER.same?.(STATEMENT_TOKENIZER.start, before[0])).toBe(false);
  });
});

describe('the colours of the tokens', () => {
  it('are a role of the theme for every token the tokenizer names, and a name for each role that is drawn', () => {
    const roles: readonly EditorSyntaxRole[] = [
      'keyword',
      'string',
      'number',
      'comment',
      'type',
      'variable',
      'key',
      'operator',
      'annotation',
      'function',
    ];
    const tokens = Object.values(TOKEN_OF);

    expect(Object.keys(COLOUR_OF).toSorted()).toEqual(tokens.toSorted());
    for (const role of Object.values(COLOUR_OF)) {
      expect(roles).toContain(role);
    }
  });

  it('set kinds, types and parameters apart from the text, and keywords, strings, numbers, comments and functions too: backtick names are coloured, in both themes', () => {
    expect(COLOUR_OF.type).toBe('annotation');
    expect(COLOUR_OF.parameter).toBe('annotation');
    expect(COLOUR_OF.keyword).toBe('keyword');
    expect(COLOUR_OF.string).toBe('string');
    expect(COLOUR_OF.number).toBe('number');
    expect(COLOUR_OF.comment).toBe('comment');
    expect(COLOUR_OF.function).toBe('function');
    expect(COLOUR_OF.procedure).toBe('function');
    expect(COLOUR_OF.property).toBe('key');
  });
});

describe('the reading of the page', () => {
  // `names.ts` reads a statement to find the labels of its node patterns. The editor reads it for colour. They are two readings of one language, and they must not disagree on what a name, a string or a comment is.
  const STATEMENTS = [
    'MATCH (w:`acme:/widgets`) RETURN w LIMIT 25',
    'MATCH (a:Widget)-[r:owns|:uses]->(b:`Gadget`), (c:Sprocket) RETURN a',
    'MATCH p = shortestPath((a:Widget)-[*..4]-(b:Gadget)) RETURN p',
    "MATCH (n) WHERE n.name = '(x:Widget)' RETURN n",
    'MATCH (n) WHERE n.name = "it\\"s (x:Widget)" RETURN n',
    "MATCH (n) WHERE n.name = 'it\\'s (x:Widget)' RETURN n",
    'MATCH (n) // (x:Widget)\nRETURN n',
    'MATCH (n) /* (x:Widget) */ RETURN n',
    'MATCH (n) WHERE n.name = `(x:Widget)` RETURN n',
    'MATCH (a:Widget) // (c:Gadget)\r\n, (b:Sprocket)\r\nRETURN a',
    'MATCH (a:Widget) // (c:Gadget)\r, (b:Sprocket)\rRETURN a',
    "MATCH (n:`odd``name`) RETURN n.`a b`, 's', 1.5",
    'MATCH (Widget) RETURN Widget',
    "MATCH (n {kind: 'Widget'}) RETURN n",
    'MATCH (Ünï:Wïdget_2 {name: $name}) RETURN Ünï',
    "CALL graph.catalog({facet: 'edgeTypes'}) YIELD type, count RETURN type",
    'MATCH (a:Widget)\n-[r]->\n(b:`two\nlines`) RETURN b',
    'AS OF now() MATCH (n:Match) RETURN n',
  ];

  it.each(STATEMENTS)('agrees on every name, string and comment of %j', (text) => {
    const theirs = tokensOf(text);
    const mine = lex(text).tokens;
    const names = (list: ReadonlyArray<{ readonly start: number; readonly end: number }>) =>
      list.map((one) => `${String(one.start)}-${String(one.end)}`);

    expect(
      names(
        mine.filter((token) => (token.kind === 'word' || token.kind === 'name') && !token.open),
      ),
    ).toEqual(names(theirs.filter((token) => token.kind === 'name')));
    expect(names(mine.filter((token) => token.kind === 'string'))).toEqual(
      names(
        theirs.filter(
          (token) =>
            token.kind === 'other' && token.value === '' && /['"]/u.test(text.charAt(token.start)),
        ),
      ),
    );
  });

  it.each(STATEMENTS)(
    'finds the labels of the node patterns of %j where the page finds them',
    (text) => {
      const classified = analyse(text).tokens.filter(
        (token) => token.role === 'type' && token.before.frames.at(-1) === 'node',
      );
      const found = classified.map((token) => `${String(token.start)}-${String(token.end)}`);

      expect(found).toEqual(
        labelsIn(text).map((place) => `${String(place.start)}-${String(place.end)}`),
      );
    },
  );
});
