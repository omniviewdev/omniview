import { Button, Text, Toggle } from '@omniviewdev/kit';
import { formatBytes } from '../model';
import type { ItemView } from '../types';
import styles from './Report.module.css';

/** The flight recording is a binary that stays on this computer: it goes in a saved bundle, never in a Send. */
export const SAVE_ONLY = new Set(['flight']);

export type IncludeListProps = {
  readonly items: readonly ItemView[];
  readonly onToggle: (id: string, on: boolean) => void;
  readonly onPreview: (item: ItemView) => void;
};

function detail(item: ItemView): string {
  const only = SAVE_ONLY.has(item.id) ? 'Save bundle only: never sent. ' : '';
  return only + base(item);
}

function base(item: ItemView): string {
  if (item.empty) {
    return item.note === '' ? 'Nothing to include.' : item.note;
  }

  const parts = [
    item.records > 0 ? `${item.records} records` : '',
    item.replaced > 0 ? `${item.replaced} replaced` : '',
  ].filter((part) => part !== '');
  return parts.join(', ');
}

/** The items the bundle holds: each with its size, a Preview and a switch. An item with nothing in it cannot be switched on. */
export function IncludeList({ items, onToggle, onPreview }: IncludeListProps) {
  return (
    <ul className={styles.rows} aria-label="What the bundle includes">
      {items.map((item) => (
        <li key={item.id} className={styles.row} data-report-part="item" data-item={item.id}>
          <Toggle
            checked={item.on}
            label={`Include ${item.title}`}
            onCheckedChange={(on) => {
              onToggle(item.id, on);
            }}
            {...(item.empty ? { disabledReason: 'This item holds nothing in the window.' } : {})}
          />
          <span className={styles.rowTitle}>
            <span>{item.title}</span>
            {detail(item) === '' ? null : (
              <Text variant="caption" tone="muted">
                {detail(item)}
              </Text>
            )}
          </span>
          <span className={styles.size}>{formatBytes(item.size)}</span>
          <Button
            variant="ghost"
            size="compact"
            description={`Preview ${item.title}`}
            onClick={() => {
              onPreview(item);
            }}
            {...(item.empty ? { disabledReason: 'This item holds nothing to preview.' } : {})}
          >
            Preview
          </Button>
        </li>
      ))}
    </ul>
  );
}
