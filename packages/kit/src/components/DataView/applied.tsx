import { useLayoutEffect, useRef, type RefObject } from 'react';
import { Button } from '../Button';
import { Chip } from '../Chip';
import { RovingGroup } from '../RovingGroup';
import styles from './DataView.module.css';

/** The filters in force on a collection, as a row of removable chips under the quick filters and the toolbar (the mock's "Applied filters"). */
export type DataViewApplied = {
  /** One chip for each, in this order. Its Remove button is named `Remove <label>`. With no items there is no row. */
  readonly items: ReadonlyArray<{
    readonly id: string;
    readonly label: string;
    readonly onRemove: () => void;
  }>;
  /** Takes every filter off at once. Absent, the row has no clear command. */
  readonly onClear?: (() => void) | undefined;
  /** The clear command's name. */
  readonly clearLabel?: string | undefined;
};

/** The control that held the focus when a control of the row was pressed, and the place the pressed chip had. */
type Leaving = { readonly control: Element; readonly index: number };

/**
 * The focus goes with the control that held it: once that control is gone, to the Remove of the chip that took its place, else the one before it, else the
 * toolbar's search, else the view's named region (the table, or the body that stands for it), and never to the document. Focus that was somewhere else, or went there meanwhile, stays (a pointer press that did not focus the control,
 * as WebKit's buttons do not). Returns what the row calls just before it acts.
 */
export function useHandOn(view: RefObject<HTMLElement | null>): (index: number) => void {
  const leaving = useRef<Leaving | undefined>(undefined);

  useLayoutEffect(() => {
    const was = leaving.current;
    if (was === undefined || was.control.isConnected) {
      return;
    }

    leaving.current = undefined;
    if (document.activeElement !== null && document.activeElement !== document.body) {
      return;
    }

    const chips = [
      ...(view.current?.querySelectorAll<HTMLElement>('[data-ov-part="chips"] button') ?? []),
    ];
    const toolbar = view.current?.querySelector('[data-ov-block="toolbar"]');
    (
      chips[Math.min(was.index, chips.length - 1)] ??
      toolbar?.querySelector<HTMLElement>('input[type="search"]') ??
      toolbar?.querySelector<HTMLElement>('button, input, a[href]') ??
      view.current?.querySelector<HTMLElement>(
        '[data-ov-part="body"][tabindex], [data-ov-part="body"] [role="region"][tabindex]',
      )
    )?.focus();
  });

  return (index) => {
    leaving.current = { control: document.activeElement ?? document.body, index };
  };
}

type AppliedFiltersProps = DataViewApplied & { readonly leave: (index: number) => void };

export function AppliedFilters({
  items,
  onClear,
  clearLabel = 'Clear filters',
  leave,
}: AppliedFiltersProps) {
  return (
    <div className={styles.applied} data-ov-block="applied">
      <RovingGroup
        data-ov-part="chips"
        label="Applied filters"
        kind="row"
        gap={8}
        wrap
        align="center"
      >
        {items.map((item, index) => (
          <Chip
            key={item.id}
            onRemove={() => {
              leave(index);
              item.onRemove();
            }}
          >
            {item.label}
          </Chip>
        ))}
      </RovingGroup>
      {onClear === undefined ? null : (
        <Button
          variant="ghost"
          size="compact"
          icon="filter-x"
          onClick={() => {
            leave(items.length);
            onClear();
          }}
        >
          {clearLabel}
        </Button>
      )}
    </div>
  );
}
