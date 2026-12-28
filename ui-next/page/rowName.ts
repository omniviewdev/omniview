import type { ListPageDefinition } from '@omniviewdev/runtime/ui/pages/v1';
import { cleanText } from '../shell/core/fields/text';

// What a person calls a row, from what the page says of it. A page that answers badly has given no name.

export function rowName<TRow>(
  rowLabel: ListPageDefinition<TRow>['rowLabel'],
  row: TRow,
): string | undefined {
  try {
    const label = rowLabel?.(row);
    return typeof label === 'string' && label.length <= 256
      ? cleanText(label, 80) || undefined
      : undefined;
  } catch {
    return undefined;
  }
}

export function identityName<TRow>(
  text: ListPageDefinition<TRow>['columns'][number]['text'],
  row: TRow,
): string | undefined {
  try {
    const label = text?.(row);
    return cleanText(typeof label === 'string' ? label : label?.[0]?.text, 80) || undefined;
  } catch {
    return undefined;
  }
}
