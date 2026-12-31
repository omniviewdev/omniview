import { isValidElement, type ReactNode } from 'react';
import type { TextRun } from '../TableFit/sample';
import { CellView, type CellViewProps } from './CellView';
import { SHOWN_TAGS, tagLabel } from './tags';

/** What stands beside the words of a state or of a chip with an icon (the glyph and the gap), and around those of a small chip (its padding, its edge and the gap to the next), in px. */
const GLYPH = 20;
const CHIP = 18;

/** The words a cell draws, for the measurement of a column that does not say its text: plain ones, or those of a `CellView`. Empty for all else, which only the drawn page could measure. */
export function drawnWords(node: ReactNode): string | readonly TextRun[] {
  if (typeof node === 'string' || typeof node === 'number') {
    return String(node);
  }

  if (!isValidElement<CellViewProps>(node) || node.type !== CellView) {
    return '';
  }

  const { cell } = node.props;
  if (cell.kind === 'text' || cell.kind === 'ref') {
    // What a plugin sends in its own code is held to no type.
    return String(cell.text);
  }

  if (cell.kind === 'status') {
    return [{ text: String(cell.label), extra: GLYPH }];
  }

  if (cell.kind === 'tags') {
    const tags = cell.items.slice(0, SHOWN_TAGS);
    return [
      {
        text: tags.map(tagLabel).join(''),
        extra: tags.reduce((sum, tag) => sum + CHIP + (tag.icon === undefined ? 0 : GLYPH), 0),
      },
    ];
  }

  return '';
}
