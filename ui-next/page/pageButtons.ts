import { isIconName } from '@omniviewdev/kit';
import type { OfferedRowButton } from './rowButtons';

const DECLARED_LIMIT = 32;

/** How many row buttons a list draws. It stands here, and not with what a press does, so that what reads it loads none of that. */
export const ROW_BUTTON_LIMIT = 4;

/** The buttons of the items a page declares (`ListPageDefinition.rowActions`). What is declared is the plugin's: an entry with no id or label is left out. */
export function pageButtons(declared: unknown): readonly OfferedRowButton[] {
  return (
    Array.isArray(declared) ? (declared.slice(0, DECLARED_LIMIT) as readonly unknown[]) : []
  ).flatMap((entry) => {
    const { id, label, icon, destructive } = (entry ?? {}) as {
      readonly id?: unknown;
      readonly label?: unknown;
      readonly icon?: unknown;
      readonly destructive?: unknown;
    };
    return typeof id === 'string' && id !== '' && typeof label === 'string' && label !== ''
      ? [
          {
            id: `page:${id}`,
            item: `page:${id}`,
            label,
            ...(typeof icon === 'string' && isIconName(icon) ? { icon } : {}),
            ...(destructive === true ? { destructive } : {}),
          },
        ]
      : [];
  });
}
