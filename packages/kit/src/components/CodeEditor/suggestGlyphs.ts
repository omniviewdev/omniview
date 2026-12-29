import type { languages } from 'monaco-editor/esm/vs/editor/editor.api.js';
import { ItemRenderer } from 'monaco-editor/esm/vs/editor/contrib/suggest/browser/suggestWidgetRenderer.js';

// A row of the list of completions draws the icon of its kind, from the engine's icon font, and the engine lets a provider choose no other for one row. A caller that offers things that have a glyph of their own (a kind of resource, a relationship) wants the
// row to draw it: the editor lets a row take the place of its icon with a node, in the one place the engine draws it (the icon slot of the row, which the engine itself uses to draw a colour or a file's icon). This reaches into the engine, which the kit pins
// exactly: when the pin moves, `suggestGlyphs.test.ts` says whether the row is still drawn the way this expects.

/** What draws the glyph of the rows that have one, by the row's completion item. */
const draws = new WeakMap<languages.CompletionItem, () => ChildNode | undefined>();

/** The node each icon slot of the list holds from the row it drew last, so that a row that takes the slot after it draws none of it. */
const placed = new WeakMap<HTMLElement, ChildNode>();

let installed = false;

function install(): void {
  if (installed) {
    return;
  }

  installed = true;
  const draw = ItemRenderer.prototype.renderElement;
  ItemRenderer.prototype.renderElement = function renderElement(
    this: unknown,
    element,
    index,
    data,
  ) {
    draw.call(this, element, index, data);
    placed.get(data.icon)?.remove();
    placed.delete(data.icon);
    const node = draws.get(element.completion)?.();
    if (node !== undefined) {
      data.icon.className = 'icon';
      data.iconContainer.className = 'icon hide';
      data.icon.append(node);
      placed.set(data.icon, node);
    }
  };
}

/** Gives the row of `suggestion` a node to draw in place of the icon of its kind. */
export function drawGlyphOf(
  suggestion: languages.CompletionItem,
  draw: () => ChildNode | undefined,
): void {
  draws.set(suggestion, draw);
  install();
}
