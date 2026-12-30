import { describe, expect, it, vi } from 'vitest';
import { admit, CONTRIBUTION_EXPORT_V1 } from './admit.js';
import {
  expectNoProse,
  MAX_NOTICE_WORDS,
  MAX_TIP_WORDS,
  MAX_WORDS,
  proseOf,
  tipProse,
  watchTips,
  wordsOf,
  wordyLabels,
} from './prose.js';

// The guard of the less-text rule, read against pages written by hand: what a surface may say (names, values, numbers, times, labels of a few words) passes, and a sentence does not, wherever it is put on the page.

function page(html: string): HTMLElement {
  const root = document.createElement('div');
  root.innerHTML = html;
  document.body.append(root);
  return root;
}

describe('wordyLabels', () => {
  const contribution = {
    plugin: { name: 'Field Notes Of Many Words' },
    rail: { icon: 'box', label: 'Field Notes Of Many Words' },
    sidebar: {
      label: 'Field Notes Of Many Words resources',
      title: 'Field Notes Of Many Words',
      nodes: [
        { id: 'all', label: 'Everything that people wrote down', icon: 'box' },
        {
          id: 'group',
          label: 'Older',
          icon: 'box',
          children: [{ id: 'by-day', label: 'Dec 7, 20:02', icon: 'box' }],
        },
      ],
    },
    pages: {
      'notes.all': {
        kind: 'list',
        definition: {
          title: 'Notes',
          nouns: { one: 'note', other: 'notes' },
          columns: [
            { id: 'who', header: 'Who wrote it down first', fit: 'text', cell: () => null },
          ],
          rowActions: [{ id: 'keep', label: 'Keep', tip: 'Keep this note forever' }],
        },
        usePage: () => ({}),
      },
    },
    palette: {
      providers: {
        notes: { kind: 'match', section: 'Notes that people kept here', match: () => [] },
      },
    },
    scopes: [
      {
        dimension: 'book',
        label: 'Book',
        icon: 'box',
        words: {
          all: 'All books',
          other: 'other books',
          search: 'Find a book by its name',
          empty: 'No book',
        },
      },
    ],
    home: 'notes.all',
  };

  it('gives each static label, title and tip over its limit, with its place, and counts no name of the plugin', () => {
    expect(wordyLabels(contribution)).toEqual([
      {
        at: 'sidebar.nodes[0].label',
        text: 'Everything that people wrote down',
        words: 5,
        limit: MAX_WORDS,
      },
      {
        at: 'pages["notes.all"].definition.columns[0].header',
        text: 'Who wrote it down first',
        words: 5,
        limit: MAX_WORDS,
      },
      {
        at: 'pages["notes.all"].definition.rowActions[0].tip',
        text: 'Keep this note forever',
        words: 4,
        limit: MAX_TIP_WORDS,
      },
      {
        at: 'palette.providers.notes.section',
        text: 'Notes that people kept here',
        words: 5,
        limit: MAX_WORDS,
      },
      { at: 'scopes[0].words.search', text: 'Find a book by its name', words: 6, limit: MAX_WORDS },
    ]);
  });

  it('reads the copy that the host admits', () => {
    const admitted = admit({
      [CONTRIBUTION_EXPORT_V1]: {
        plugin: { name: 'Notes' },
        sidebar: {
          label: 'Notes',
          title: 'Notes',
          nodes: [{ id: 'all', label: 'Everything that people wrote down', icon: 'box' }],
        },
        pages: {
          all: {
            kind: 'custom',
            scope: 'plugin',
            title: 'Every note of every book',
            icon: 'box',
            Body: () => null,
          },
        },
        home: 'all',
      },
    });
    expect(
      admitted.ok ? wordyLabels(admitted.contribution).map((entry) => entry.at) : admitted.problems,
    ).toEqual(['sidebar.nodes[0].label', 'pages.all.title']);
  });

  it('fails when it is given no contribution, rather than finding nothing in it', () => {
    const behindGetters = Object.defineProperties(
      {},
      { plugin: { get: () => contribution.plugin }, pages: { get: () => contribution.pages } },
    );
    for (const given of [
      undefined,
      null,
      {},
      () => contribution,
      contribution.sidebar,
      { [CONTRIBUTION_EXPORT_V1]: contribution },
      behindGetters,
    ]) {
      expect(() => wordyLabels(given)).toThrow(
        'wordyLabels: expected a contribution, with plugin and pages',
      );
    }
  });

  it('counts no name the caller lists, a tip has one line, and one object in two places is read in both', () => {
    const shared = [
      {
        id: 'one',
        label: 'Transit gateway route table attachment',
        tip: 'Stop\nIt ends every run',
      },
    ];
    const given = {
      plugin: { name: 'Notes' },
      pages: {},
      sidebar: { nodes: shared, panes: [{ nodes: shared }] },
    };

    expect(wordyLabels(given, { names: ['Transit gateway route table attachment'] })).toEqual([
      { at: 'sidebar.nodes[0].tip', text: 'It ends every run', words: 4, limit: 0 },
      { at: 'sidebar.panes[0].nodes[0].tip', text: 'It ends every run', words: 4, limit: 0 },
    ]);
  });

  it('runs no hook and no getter of the bundle, and ends on a tree that holds itself', () => {
    const run = vi.fn(() => 'a label of far too many words');
    const node: Record<string, unknown> = { label: 'One' };
    node.children = [node];
    Object.defineProperty(node, 'title', { get: run, enumerable: true });

    expect(
      wordyLabels({
        plugin: { name: 'Notes' },
        pages: {},
        sidebar: { nodes: [node], useNodes: run },
        panel: { tools: { one: { label: 'Tool', Body: run, card: run } } },
      }),
    ).toEqual([]);
    expect(run).not.toHaveBeenCalled();
  });
});

describe('wordsOf', () => {
  it('counts runs of letters, and not a number, a time, a name with a digit, a code in capitals or a part of a date', () => {
    expect(wordsOf('Dec 7, 20:02')).toEqual([]);
    expect(wordsOf('Tuesday, Dec 8 · 05:18:40 CST')).toEqual([]);
    expect(wordsOf('9 s ago')).toEqual(['s']);
    expect(wordsOf('checkout-api-bf88945f4-b4pzm')).toEqual([]);
    expect(wordsOf('7 resources · 6 relationships')).toEqual(['resources', 'relationships']);
    expect(wordsOf('Back to live')).toEqual(['Back', 'to', 'live']);
    expect(wordsOf('Choose a kind to find a resource of it by name.')).toHaveLength(11);
  });
});

describe('proseOf', () => {
  it('passes a surface of names, values, numbers, times and labels of a few words', () => {
    const root = page(
      '<div><span>Deployment checkout-api</span><span>Dec 8, 05:18:40 CST</span><span>9 s ago</span><span>7 resources · 6 relationships</span><span>Not recorded yet</span><button>Back to live</button><span>250+</span></div>',
    );
    expect(proseOf(root)).toEqual([]);
    expectNoProse(root);
  });

  it('fails a sentence, and names it with its words and its limit', () => {
    const root = page('<p>Choose a kind to find a resource of it by name.</p>');
    const found = proseOf(root);
    expect(found).toHaveLength(1);
    expect(found[0]).toMatchObject({
      text: 'Choose a kind to find a resource of it by name.',
      words: 11,
      limit: MAX_WORDS,
    });
    expect(() => {
      expectNoProse(root);
    }).toThrow(/11 words \(at most 4\): "Choose a kind to find a resource of it by name\."/u);
  });

  it('allows four words in a text node and not five', () => {
    expect(proseOf(page('<span>Not recorded at this</span>'))).toEqual([]);
    expect(proseOf(page('<span>Not recorded at this time</span>'))).toHaveLength(1);
    expect(proseOf(page('<span>Not recorded at this time</span>'), { max: 5 })).toEqual([]);
  });

  it('reads a sentence split into inline pieces as the one text of the element that holds it', () => {
    expect(
      proseOf(page('<p>The <b>graph</b> has more resources than one read holds</p>')),
    ).toHaveLength(1);
  });

  it('does not read what was moved off the page: a tip, a dialog, a popover, hidden text and visually hidden text', () => {
    const root = page(
      [
        '<span role="tooltip">A long sentence that is a tooltip and says a good deal</span>',
        '<div role="dialog"><p>A long sentence in a dialog that explains the whole page</p></div>',
        '<div role="alertdialog"><p>A long sentence in a confirm dialog that warns about the choice</p></div>',
        '<div popover><p>A long sentence in a popover that holds the guide of the page</p></div>',
        '<div hidden>A long sentence that is not drawn at all on the page</div>',
        '<div class="TimeAxis-module_hidden_4Vtk6q">A long sentence only for a screen reader of the page</div>',
        '<div class="visuallyHidden-module_root_ab12cd">A long sentence only for a screen reader too</div>',
      ].join(''),
    );
    expect(proseOf(root)).toEqual([]);
  });

  it('reads a banner whole: eight words in all, a time and the commands not counted', () => {
    const banner = (message: string): string =>
      `<div data-ov-part="notice"><div data-ov-part="message"><strong>Dec 7, 20:02</strong> ${message}</div><div data-ov-part="actions"><button>Back to live to read the graph as it is now</button></div></div>`;
    expect(proseOf(page(banner('This is a past state of the graph')))).toEqual([]);
    const found = proseOf(page(banner('This is a past state of the graph now')));
    expect(found).toHaveLength(1);
    expect(found[0]).toMatchObject({ words: MAX_NOTICE_WORDS + 1, limit: MAX_NOTICE_WORDS });
    expect(found[0]?.element.getAttribute('data-ov-part')).toBe('notice');
  });

  it('does not read what the caller names as data: a selector, an element marked as data, or a text it exempts', () => {
    const root = page(
      '<div class="editor">MATCH (n) RETURN n.name AS name LIMIT 5000 and more words</div><p data-ov-prose="data">A resource with a long name that has spaces in it</p><p>My Very Long Cluster Name Here</p>',
    );
    // The element marked as data is never read.
    expect(proseOf(root)).toHaveLength(2);
    expect(proseOf(root, { ignore: '.editor' })).toHaveLength(1);
    expect(
      proseOf(root, { ignore: ['.editor'], exempt: (text) => text.startsWith('My ') }),
    ).toHaveLength(0);
  });

  it('counts only the elements under the root it is given', () => {
    const outside = page('<p>A long sentence outside of the surface that is read</p>');
    const inside = document.createElement('div');
    inside.innerHTML = '<span>Fine</span>';
    outside.append(inside);
    expect(proseOf(inside)).toEqual([]);
  });
});

describe('wordsOf with the names of the caller', () => {
  it('does not count a name that the caller lists, of one word or of several, and counts the words around it', () => {
    expect(wordsOf('Not observed: Widget, Gadget', ['Widget', 'Gadget'])).toEqual([
      'Not',
      'observed',
    ]);
    expect(wordsOf('Not recorded: Runs on', ['Runs on', 'Runs'])).toEqual(['Not', 'recorded']);
    expect(wordsOf('Not observed: Widget, Gadget')).toEqual([
      'Not',
      'observed',
      'Widget',
      'Gadget',
    ]);
  });

  it('takes out whole words only: a name inside another word is not taken out', () => {
    expect(wordsOf('Widgets', ['Widget'])).toEqual(['Widgets']);
    expect(wordsOf('A.b (c)', ['A.b'])).toEqual(['c']);
  });

  it('applies to the visible text too', () => {
    const root = page('<p>Widget Gadget Sprocket Cog Dial</p>');
    expect(proseOf(root)).toHaveLength(1);
    expect(proseOf(root, { names: ['Widget', 'Gadget', 'Sprocket', 'Cog', 'Dial'] })).toEqual([]);
  });
});

describe('tips', () => {
  const surface = (tips: string): HTMLElement => page(`<div>${tips}</div>`);

  it('reads no tip unless the caller asks: a surface that does not follow the rule of names has not asked', () => {
    const root = surface(
      '<span data-ov-tip="A sentence that goes on and on and says a good deal">x</span>',
    );
    expect(proseOf(root)).toEqual([]);
    expect(proseOf(root, { tips: true })).toHaveLength(1);
  });

  it('passes a tip that is a name: at most three words, the values it holds, and a shortcut that the trigger names', () => {
    const root = surface(
      [
        '<span data-ov-tip="Partly observed">a</span>',
        '<span data-ov-tip="Not observed \u00b7 16 min \u00b7 Dec 4, 14:33 \u2013 Dec 4, 14:50">b</span>',
        '<span data-ov-tip="Removed Dec 4, 14:24">c</span>',
        '<span data-ov-tip="Run\n\u2318\u21b5" data-ov-tip-shortcut="\u2318\u21b5">d</span>',
        '<span data-ov-tip="Kind: acme:/widgets">e</span>',
      ].join(''),
    );
    expect(proseOf(root, { tips: true })).toEqual([]);
    expectNoProse(root, { tips: true });
  });

  it(`fails a tip of more than ${String(MAX_TIP_WORDS)} words, and names its first line with its words`, () => {
    const root = surface('<span data-ov-tip="Choose a resource to see when it changed">x</span>');
    const found = proseOf(root, { tips: true });
    expect(found).toHaveLength(1);
    expect(found[0]).toMatchObject({
      kind: 'tip',
      text: 'Choose a resource to see when it changed',
      words: 8,
      limit: MAX_TIP_WORDS,
    });
    expect(() => {
      expectNoProse(root, { tips: true });
    }).toThrow(/a tip of 8 words \(at most 3\): "Choose a resource to see when it changed"/u);
  });

  it('fails a second line that is not the shortcut the trigger names: a sentence, a shortcut it does not name, and a line after the shortcut', () => {
    const second = proseOf(
      surface('<span data-ov-tip="Partly observed\nThe rest is unknown.">x</span>'),
      { tips: true },
    );
    expect(second).toHaveLength(1);
    expect(second[0]).toMatchObject({ kind: 'tip-line', text: 'The rest is unknown.' });
    expect(() => {
      expectNoProse(surface('<span data-ov-tip="Partly observed\nThe rest is unknown.">x</span>'), {
        tips: true,
      });
    }).toThrow(/a tip with a second line that is not its shortcut: "The rest is unknown\."/u);
    // A chord that the trigger does not name is a second line like any other: only a trigger that says what its chord is has one.
    expect(
      proseOf(surface('<span data-ov-tip="Run\n\u2318\u21b5">x</span>'), { tips: true }),
    ).toHaveLength(1);
    // The shortcut is the last line.
    expect(
      proseOf(
        surface(
          '<span data-ov-tip="Run\n\u2318\u21b5\nMore." data-ov-tip-shortcut="\u2318\u21b5">x</span>',
        ),
        { tips: true },
      ).map((entry) => entry.text),
    ).toEqual(['\u2318\u21b5', 'More.']);
  });

  it('does not count the names the caller lists, so that a tip may name the kinds it speaks of', () => {
    const root = surface('<span data-ov-tip="Not observed: Widget, Gadget, Sprocket">x</span>');
    expect(proseOf(root, { tips: true })).toHaveLength(1);
    expect(proseOf(root, { tips: true, names: ['Widget', 'Gadget', 'Sprocket'] })).toEqual([]);
  });

  it('reads a tip in a dialog and in a popover, where the text is not read, but not one that is hidden, marked as data or in what the caller ignores', () => {
    const long = 'data-ov-tip="A sentence that goes on and on and says a good deal"';
    const root = surface(
      [
        `<div role="dialog"><span ${long}>a</span></div>`,
        `<div popover><span ${long}>b</span></div>`,
        `<div hidden><span ${long}>c</span></div>`,
        `<p data-ov-prose="data"><span ${long}>d</span></p>`,
        `<div class="editor"><span ${long}>e</span></div>`,
      ].join(''),
    );
    expect(
      proseOf(root, { tips: true, ignore: '.editor' }).map((entry) => entry.element.textContent),
    ).toEqual(['a', 'b']);
  });
});

describe('watchTips', () => {
  const tip = (text: string): HTMLElement => {
    const element = document.createElement('span');
    element.setAttribute('data-ov-tip', text);
    return element;
  };

  it('reads the tips that stand and every tip set while it watches, a tip that a later render replaced too, and returns each fault once', () => {
    const root = page('<div></div>');
    root.append(tip('A sentence that stands before the watch begins'));
    const watch = watchTips(root);
    const early = tip('Fine');
    root.append(early, tip('A sentence that is set and then removed again'));
    root.lastElementChild?.remove();
    early.setAttribute('data-ov-tip', 'A sentence that replaces the name of a tip');
    root.append(tip('A sentence that is set and then removed again'));
    expect(
      watch
        .stop()
        .map((entry) => entry.text)
        .sort(),
    ).toEqual([
      'A sentence that is set and then removed again',
      'A sentence that replaces the name of a tip',
      'A sentence that stands before the watch begins',
    ]);
  });

  it('says nothing for tips that are names, and stops reading when it is stopped', () => {
    const root = page('<div></div>');
    const watch = watchTips(root);
    root.append(tip('Partly observed'));
    expect(watch.stop()).toEqual([]);
    root.append(tip('A sentence set after the watch was stopped'));
    expect(watch.stop()).toEqual([]);
  });

  it('is limited to what is inside the element it is told of, and leaves out what the caller ignores and what is not drawn', () => {
    const root = page('<div data-part="page"></div><div data-part="window"></div>');
    const watch = watchTips(root, { within: '[data-part="page"]', ignore: '.editor' });
    const sentence = 'A sentence that goes on and on and says a good deal';
    root.querySelector('[data-part="page"]')?.append(tip(sentence));
    root
      .querySelector('[data-part="window"]')
      ?.append(tip('Another sentence that goes on and on and says a deal'));
    const editor = document.createElement('div');
    editor.className = 'editor';
    editor.append(tip('A sentence of the editor that goes on and on'));
    root.querySelector('[data-part="page"]')?.append(editor);
    expect(watch.stop().map((entry) => entry.text)).toEqual([sentence]);
  });

  it('uses the names of the caller', () => {
    const root = page('<div></div>');
    const watch = watchTips(root, { names: ['Widget', 'Gadget'] });
    root.append(tip('Not observed: Widget, Gadget'));
    expect(watch.stop()).toEqual([]);
  });
});

// A time, a number, a code and a name of the page are values, not words: a tip that holds one is still a name, and a tip of four words is not one whatever values stand beside them.
describe('a tip that holds a value', () => {
  const read = (text: string, names?: readonly string[]) => {
    const element = document.createElement('span');
    element.setAttribute('data-ov-tip', text);
    return tipProse(element, names);
  };

  it('counts the words of a tip, and not its times, numbers, codes or names', () => {
    expect(read('Removed Nov 14, 13:26:40')).toEqual([]);
    expect(read('Began ~ Nov 17, 02:00:00 – Nov 17, 02:15:00')).toEqual([]);
    expect(read('Not observed · Nov 5, 00:00 – Nov 7, 00:00')).toEqual([]);
    expect(read('Not observed: Widget, Gadget', ['Widget', 'Gadget'])).toEqual([]);
    expect(read('Limit: 250')).toEqual([]);
  });

  it('refuses four words, whatever values stand beside them', () => {
    expect(read('Removed a long time ago, Nov 14, 13:26:40')).toHaveLength(1);
    expect(read('Not observed: Widget, Gadget, Cog')).toHaveLength(1);
  });
});
