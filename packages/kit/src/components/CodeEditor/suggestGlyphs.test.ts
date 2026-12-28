import type { languages } from 'monaco-editor/esm/vs/editor/editor.api.js';
import { ItemRenderer } from 'monaco-editor/esm/vs/editor/contrib/suggest/browser/suggestWidgetRenderer.js';
import { describe, expect, it, vi, type Mock } from 'vitest';
import { drawGlyphOf } from './suggestGlyphs';

// The row of the list of completions is the engine's own, and a glyph takes the place of the icon of its kind in it. This is run against the engine's own renderer, at the version the kit pins: when the pin moves and the renderer draws a row another way, this fails
// and says so, rather than a person finding rows without their glyphs.

type Completion = languages.CompletionItem;
type Row = {
  readonly root: HTMLElement;
  readonly left: HTMLElement;
  readonly right: HTMLElement;
  readonly icon: HTMLElement;
  readonly colorspan: HTMLElement;
  readonly iconContainer: HTMLElement;
  readonly iconLabel: { readonly setLabel: Mock };
  readonly parametersLabel: HTMLElement;
  readonly detailsLabel: HTMLElement;
  readonly readMore: HTMLElement;
  readonly configureFont: Mock;
};

const CLASS: languages.CompletionItemKind = 5;
const KEYWORD: languages.CompletionItemKind = 17;

/** The parts of a row as the engine's renderer makes them in its template (`renderTemplate`). */
function rowOf(): Row {
  const part = (name: string, parent?: HTMLElement) => {
    const element = document.createElement('div');
    element.className = name;
    parent?.append(element);
    return element;
  };

  const root = part('monaco-list-row');
  const icon = part('icon', root);
  const colorspan = part('colorspan', icon);
  const contents = part('contents', root);
  const main = part('main', contents);
  const iconContainer = part('icon-label codicon', main);
  const left = part('left', main);
  const right = part('right', main);
  return {
    root,
    left,
    right,
    icon,
    colorspan,
    iconContainer,
    iconLabel: { setLabel: vi.fn() },
    parametersLabel: part('signature-label', left),
    detailsLabel: part('details-label', right),
    readMore: part('readMore', right),
    configureFont: vi.fn(),
  };
}

function render(completion: Completion, row: Row): void {
  const renderer = Object.create(ItemRenderer.prototype) as {
    renderElement(element: unknown, index: number, data: Row): void;
  };
  Object.assign(renderer, {
    _editor: {
      getOption: () => ({ showInlineDetails: true }),
      getOptions: () => ({ get: () => ({}) }),
    },
    _themeService: { getFileIconTheme: () => ({ hasFileIcons: false, hasFolderIcons: false }) },
  });
  const textLabel =
    typeof completion.label === 'string' ? completion.label : completion.label.label;
  renderer.renderElement({ completion, textLabel, score: [-100, 0] }, 0, row);
}

const completion = (more: Partial<Completion> = {}): Completion => ({
  label: 'Widgets',
  kind: CLASS,
  insertText: '`widgets`',
  range: { startLineNumber: 1, startColumn: 1, endLineNumber: 1, endColumn: 1 },
  ...more,
});

describe('a row of the list of completions that has a glyph', () => {
  it('draws the glyph in the icon slot of the row, and not the icon of its kind', () => {
    const row = rowOf();
    const glyph = document.createElement('span');
    const widgets = completion();
    drawGlyphOf(widgets, () => glyph);
    render(widgets, row);

    expect(row.icon.className).toBe('icon');
    expect(row.icon.contains(glyph)).toBe(true);
    expect(row.iconContainer.className).toBe('icon hide');
    expect(row.iconLabel.setLabel).toHaveBeenCalledWith('Widgets', undefined, expect.anything());
  });

  it('is drawn again as it was for the next item of the same row when that has none: no glyph stays, and the icon of its kind is back', () => {
    const row = rowOf();
    const glyph = document.createElement('span');
    const widgets = completion();
    drawGlyphOf(widgets, () => glyph);
    render(widgets, row);
    render(completion({ label: 'MATCH', kind: KEYWORD }), row);

    expect(row.icon.contains(glyph)).toBe(false);
    expect(row.icon.className).toBe('icon hide');
    expect(row.iconContainer.classList.contains('suggest-icon')).toBe(true);
    expect(row.iconContainer.className).not.toContain('hide');
  });

  it('draws the glyph of the next item that has one in place of the last, once', () => {
    const row = rowOf();
    const [one, two] = [document.createElement('span'), document.createElement('i')];
    const first = completion();
    const second = completion({ label: 'Gadgets' });
    drawGlyphOf(first, () => one);
    drawGlyphOf(second, () => two);
    render(first, row);
    render(second, row);

    expect(row.icon.contains(one)).toBe(false);
    expect(row.icon.querySelectorAll('i')).toHaveLength(1);
    expect(row.icon.querySelector('.colorspan')).toBe(row.colorspan);
  });

  it('leaves a row that has none as the engine draws it, and a glyph that cannot be drawn leaves the icon of the kind', () => {
    const plain = rowOf();
    render(completion({ kind: KEYWORD }), plain);
    expect(plain.icon.className).toBe('icon hide');
    expect(plain.iconContainer.className).toContain('suggest-icon');

    const none = rowOf();
    const undrawn = completion();
    drawGlyphOf(undrawn, () => undefined);
    render(undrawn, none);
    expect(none.icon.className).toBe('icon hide');
    expect(none.iconContainer.className).toContain('suggest-icon');
  });

  it('keeps the words of the row: the label with its detail and description, which are not part of the icon slot', () => {
    const row = rowOf();
    const described = completion({
      label: { label: 'Widgets', detail: ' acme:/widgets', description: '12' },
    });
    drawGlyphOf(described, () => document.createElement('span'));
    render(described, row);

    expect(row.parametersLabel.textContent).toBe(' acme:/widgets');
    expect(row.detailsLabel.textContent).toBe('12');
    expect(row.root.classList.contains('string-label')).toBe(false);
  });
});
