import { describe, expect, it } from 'vitest';
import { kindHintsOf, labelsIn, quoted, withToken, type KindName } from './names';

// How a statement writes the names of kinds and where it names one in a node pattern: the labels of the patterns as the language reads them, and the ones of them that are how the page names a kind and are no token of the history.

const KINDS: readonly KindName[] = [
  { token: 'widgets', name: 'Widget' },
  { token: 'acme.example/gadgets', name: 'Gadget' },
  { token: 'acme.example/sprockets', name: 'Sprocket' },
];

const labels = (text: string): string[] => labelsIn(text).map((place) => place.label);

describe('a name in a statement', () => {
  it('is written in backticks, a backtick in it twice', () => {
    expect(quoted('acme.example/gadgets')).toBe('`acme.example/gadgets`');
    expect(quoted('odd`name')).toBe('`odd``name`');
  });
});

describe('the labels of the node patterns of a statement', () => {
  it('are the name after the colon of a pattern, with or without a variable and with or without what follows it', () => {
    expect(labels('MATCH (n:Widget) RETURN n')).toEqual(['Widget']);
    expect(labels('MATCH (:Widget) RETURN 1')).toEqual(['Widget']);
    expect(labels("MATCH (n:Widget {name: 'a'}) RETURN n")).toEqual(['Widget']);
    expect(labels('MATCH (n) RETURN n')).toEqual([]);
  });

  it('say where each is written, as offsets of the text, a name in backticks with its backticks', () => {
    const text = 'MATCH (a:Widget)-[r:owns]->(b:`Odd``Name`) RETURN a, b';

    expect(labelsIn(text)).toEqual([
      { label: 'Widget', start: 9, end: 15 },
      { label: 'Odd`Name', start: text.indexOf('`Odd'), end: text.indexOf('`)') + 1 },
    ]);
    expect(text.slice(9, 15)).toBe('Widget');
  });

  it('are those of every pattern of the statement, in order, and never the type of a relationship', () => {
    expect(labels('MATCH (a:Widget)-[r:owns|:uses]->(b:`Gadget`), (c:Sprocket) RETURN a')).toEqual([
      'Widget',
      'Gadget',
      'Sprocket',
    ]);
    expect(labels('MATCH p = shortestPath((a:Widget)-[*..4]-(b:Gadget)) RETURN p')).toEqual([
      'Widget',
      'Gadget',
    ]);
  });

  it('are not a variable, the key of a map, a string or a comment that looks like a pattern', () => {
    expect(labels('MATCH (Widget) RETURN Widget')).toEqual([]);
    expect(labels("MATCH (n {kind: 'Widget'}) RETURN n")).toEqual([]);
    expect(labels("MATCH (n) WHERE n.name = '(x:Widget)' RETURN n")).toEqual([]);
    expect(labels('MATCH (n) WHERE n.name = "it\\"s (x:Widget)" RETURN n')).toEqual([]);
    expect(labels("MATCH (n) WHERE n.name = 'it\\'s (x:Widget)' RETURN n")).toEqual([]);
    expect(labels('MATCH (n) // (x:Widget)\nRETURN n')).toEqual([]);
    expect(labels('MATCH (n) /* (x:Widget) */ RETURN n')).toEqual([]);
    expect(labels('MATCH (n) WHERE n.name = `(x:Widget)` RETURN n')).toEqual([]);
  });

  it('end a comment at any line break, so the lines after it are read, and read a statement whose line breaks are a pair', () => {
    expect(labels('MATCH (a:Widget) // (c:Gadget)\r\n, (b:Sprocket)\r\nRETURN a')).toEqual([
      'Widget',
      'Sprocket',
    ]);
    expect(labels('MATCH (a:Widget) // (c:Gadget)\r, (b:Sprocket)\rRETURN a')).toEqual([
      'Widget',
      'Sprocket',
    ]);
  });

  it('are words as the language reads them: letters, digits and underscores, any letter, and a keyword is a name where a name stands', () => {
    expect(labels('MATCH (n:Widget_2) RETURN n')).toEqual(['Widget_2']);
    expect(labels('MATCH (n:Größe) RETURN n')).toEqual(['Größe']);
    expect(labels('MATCH (n:Match)-[r]-(m:Order) RETURN n')).toEqual(['Match', 'Order']);
  });

  it('are placed by the units of the text after characters outside the basic plane, which take two', () => {
    const text = "MATCH (a:Widget {name: '😀😀'}), (b:Gadget) RETURN a";
    const [, gadget] = labelsIn(text);

    expect(gadget).toEqual({
      label: 'Gadget',
      start: text.indexOf('Gadget'),
      end: text.indexOf('Gadget') + 6,
    });
  });

  it('are those that are there when the text ends inside a string, a name or a comment: the statement was refused, and nothing loops', () => {
    expect(labels("MATCH (n:Widget) WHERE n.name = 'abc")).toEqual(['Widget']);
    expect(labels('MATCH (n:Widget) /* never closed')).toEqual(['Widget']);
    expect(labels('MATCH (n:Widget), (m:`Gadget')).toEqual(['Widget']);
    expect(labels('MATCH (n:')).toEqual([]);
    expect(labels('')).toEqual([]);
  });
});

describe('the names of kinds that a statement writes as the page says them', () => {
  it('are the labels that equal the name the page gives a kind, ignoring case, with the kind', () => {
    const [hint, ...more] = kindHintsOf('MATCH (n:Widget) RETURN n', KINDS);

    expect(more).toEqual([]);
    expect(hint).toEqual({
      label: 'Widget',
      kinds: [{ token: 'widgets', name: 'Widget' }],
      at: [{ label: 'Widget', start: 9, end: 15 }],
    });
    expect(
      kindHintsOf('MATCH (a:widget), (b:GADGET) RETURN a', KINDS).map((one) => [
        one.label,
        one.kinds.map((kind) => kind.token),
      ]),
    ).toEqual([
      ['widget', ['widgets']],
      ['GADGET', ['acme.example/gadgets']],
    ]);
  });

  it('are none when the label is a token of the history, which is the history’s own word, even when it is also the name the page gives another kind', () => {
    expect(kindHintsOf('MATCH (n:widgets) RETURN n', KINDS)).toEqual([]);
    expect(kindHintsOf('MATCH (n:`acme.example/gadgets`) RETURN n', KINDS)).toEqual([]);

    const crossed: readonly KindName[] = [
      { token: 'Widget', name: 'Part' },
      { token: 'parts', name: 'Widget' },
    ];
    expect(kindHintsOf('MATCH (n:Widget) RETURN n', crossed)).toEqual([]);
    expect(kindHintsOf('MATCH (n:Part) RETURN n', crossed).map((hint) => hint.kinds)).toEqual([
      [{ token: 'Widget', name: 'Part' }],
    ]);
  });

  it('are none when the label is no name of a kind, or the page knows no kind', () => {
    expect(kindHintsOf('MATCH (n:Cog) RETURN n', KINDS)).toEqual([]);
    expect(kindHintsOf('MATCH (n:Widget) RETURN n', [])).toEqual([]);
    expect(
      kindHintsOf("MATCH (n:Widget {name: 'Gadget'}) RETURN n.name AS Sprocket", [
        { token: 'widgets', name: 'Widget' },
      ]).map((hint) => hint.label),
    ).toEqual(['Widget']);
  });

  it('are found for a name with spaces and punctuation, written in backticks, whose token has them too', () => {
    const kinds: readonly KindName[] = [
      { token: 'acme.example/left-hand-widgets', name: 'Left-hand Widget (legacy)' },
    ];
    const text = 'MATCH (n:`Left-hand Widget (legacy)`) RETURN n';
    const [hint] = kindHintsOf(text, kinds);

    expect(hint?.label).toBe('Left-hand Widget (legacy)');
    expect(hint === undefined ? '' : withToken(text, hint, 'acme.example/left-hand-widgets')).toBe(
      'MATCH (n:`acme.example/left-hand-widgets`) RETURN n',
    );
  });

  it('are found for a name with a backtick in it, which a statement writes twice, and the token is written the same way', () => {
    const kinds: readonly KindName[] = [{ token: 'acme`odd', name: 'Odd`Widget' }];
    const text = 'MATCH (n:`Odd``Widget`) RETURN n';
    const [hint] = kindHintsOf(text, kinds);

    expect(hint?.label).toBe('Odd`Widget');
    expect(hint === undefined ? '' : withToken(text, hint, 'acme`odd')).toBe(
      'MATCH (n:`acme``odd`) RETURN n',
    );
  });

  it('name every kind that shares the name, by token, so that none is chosen for the person', () => {
    const kinds: readonly KindName[] = [
      { token: 'beta.example/reports', name: 'Report' },
      { token: 'acme.example/reports', name: 'Report' },
      { token: 'widgets', name: 'Widget' },
    ];
    const [hint, ...more] = kindHintsOf('MATCH (n:Report) RETURN n', kinds);

    expect(more).toEqual([]);
    expect(hint?.kinds).toEqual([
      { token: 'acme.example/reports', name: 'Report' },
      { token: 'beta.example/reports', name: 'Report' },
    ]);
  });

  it('count a kind once when the page lists it twice', () => {
    const [hint] = kindHintsOf('MATCH (n:Widget) RETURN n', [...KINDS, ...KINDS]);

    expect(hint?.kinds).toHaveLength(1);
  });

  it('treat a token that is also its name as a token when written as it is, and as a name when it is not: only the case differs', () => {
    const kinds: readonly KindName[] = [{ token: 'widgets', name: 'widgets' }];

    expect(kindHintsOf('MATCH (n:widgets) RETURN n', kinds)).toEqual([]);
    expect(kindHintsOf('MATCH (n:Widgets) RETURN n', kinds).map((hint) => hint.kinds)).toEqual([
      [{ token: 'widgets', name: 'widgets' }],
    ]);
  });

  it('are one for a label written more than once, with every place, and one for each label as it is written, in order of its first place', () => {
    const text = 'MATCH (a:Widget)-[r]-(b:Gadget), (c:Widget) RETURN a';
    const hints = kindHintsOf(text, KINDS);

    expect(hints.map((hint) => [hint.label, hint.at.map((place) => place.start)])).toEqual([
      ['Widget', [9, text.lastIndexOf('Widget')]],
      ['Gadget', [text.indexOf('Gadget')]],
    ]);
  });
});

describe('a label written as a token', () => {
  const text = "MATCH (a:Widget {name: '😀'})-[r]-(b:Gadget), (c:Widget) // (d:Widget)\r\nRETURN a";

  it('replaces every place the label is written and nothing else: what is between, what is before and what follows is as it was', () => {
    const [widget] = kindHintsOf(text, KINDS);

    expect(widget === undefined ? '' : withToken(text, widget, 'widgets')).toBe(
      "MATCH (a:`widgets` {name: '😀'})-[r]-(b:Gadget), (c:`widgets`) // (d:Widget)\r\nRETURN a",
    );
  });

  it('is the token in backticks whatever the token is, and the text itself when the hint is of nothing', () => {
    const [, gadget] = kindHintsOf(text, KINDS);

    expect(gadget === undefined ? '' : withToken(text, gadget, 'acme.example/gadgets')).toContain(
      '(b:`acme.example/gadgets`)',
    );
    expect(withToken(text, { label: 'Cog', kinds: [], at: [] }, 'cogs')).toBe(text);
  });
});
