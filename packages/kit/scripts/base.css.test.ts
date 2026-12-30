import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { cssRules } from './cssRules.ts';

const css = await readFile(path.join(import.meta.dirname, '../src/styles/base.css'), 'utf8');
/** What the stylesheet says of an element by its name alone. */
const said = (tag: string) =>
  Object.assign(
    {},
    ...cssRules(css)
      .filter(({ selector }) => selector.split(/,\s*/).includes(tag))
      .map(({ declarations }) => declarations),
  ) as Record<string, string>;

// Defaults of a web page that a desktop window does not have. Both are the engine's own rules for the element, so what the document inherits does not undo them.
describe('the base stylesheet', () => {
  it('keeps the text of a dialog from being selected, as the rest of the window', () => {
    expect(said('dialog')).toEqual({ '-webkit-user-select': 'none', 'user-select': 'none' });
  });

  it.each(["dialog [role='alert']", 'dialog pre'])('leaves %s to be copied', (part) => {
    expect(said(part)['user-select']).toBe('text');
  });

  it('keeps links and pictures from being dragged, but for one that says it can be', () => {
    expect(said("a:not([draggable='true'])")['-webkit-user-drag']).toBe('none');
    expect(said("img:not([draggable='true'])")['-webkit-user-drag']).toBe('none');
    expect(said('a')).toEqual({});
    expect(said('img')).toEqual({});
  });

  it('draws the one focus ring, for the keyboard only', () => {
    expect(said(':focus-visible')).toEqual({
      outline: 'var(--ov-focus-ring-width) solid var(--ov-focus-ring)',
    });
  });
});
