import { describe, expect, it } from 'vitest';
import { expectNoProse, MAX_NOTICE_WORDS, MAX_WORDS, proseOf, wordsOf } from './prose';

// The guard of the less-text rule, read against pages written by hand: what a surface may say (names, values, numbers, times, labels of a few words) passes, and a sentence does not, wherever it is put on the page.

function page(html: string): HTMLElement {
  const root = document.createElement('div');
  root.innerHTML = html;
  document.body.append(root);
  return root;
}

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
    expect(found[0]).toMatchObject({ text: 'Choose a kind to find a resource of it by name.', words: 11, limit: MAX_WORDS });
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
    expect(proseOf(page('<p>The <b>graph</b> has more resources than one read holds</p>'))).toHaveLength(1);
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
    expect(proseOf(root, { ignore: ['.editor'], exempt: (text) => text.startsWith('My ') })).toHaveLength(0);
  });

  it('counts only the elements under the root it is given', () => {
    const outside = page('<p>A long sentence outside of the surface that is read</p>');
    const inside = document.createElement('div');
    inside.innerHTML = '<span>Fine</span>';
    outside.append(inside);
    expect(proseOf(inside)).toEqual([]);
  });
});
