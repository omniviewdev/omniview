import { memo } from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import { Button } from '../Button';
import { Count } from '../Count';
import { Icon } from '../Icon';
import { menuTrigger } from '../Menu';
import { ResourceGlyph } from '../ResourceGlyph';
import { Status, type StatusRefinement, type StatusRole } from '../Status';
import { tip } from '../TooltipHost';
import styles from './PagedPicker.module.css';

type RowProps = {
  /** The id the list's `aria-activedescendant` names. */
  readonly id: string;
  /** The row's place among the rows, which the delegated handlers of the list read. */
  readonly index: number;
  /** How many rows the set has, when the catalog says (-1 when it does not). */
  readonly size: number;
  readonly checked: boolean;
  readonly active: boolean;
};

type OptionRowProps = RowProps & {
  readonly label: string;
  /** The values of the dimensions the row has, joined: the second line. */
  readonly values: string;
  readonly stateLabel: string | undefined;
  readonly stateRole: StatusRole | undefined;
  readonly stateQueued: boolean;
  readonly stateRefinement: StatusRefinement | undefined;
  /** Why the row is in its state: its tooltip. */
  readonly note: string | undefined;
  readonly figure: string | undefined;
  /** What the row is drawn as: a 16 px glyph between its mark and its label. The same object while the row is the same, so the memo holds. Absent: none. */
  readonly visual: VisualRef | undefined;
  /** The id of the row's catalog entry: what its menu is asked for. */
  readonly rowId: string;
  /** The id of the menu a right press on the row opens (`useMenu`); absent: the row has none. */
  readonly menu: string | undefined;
};

/** The box that says a row is chosen: the 16 px mark of a choice, drawn by the stylesheet, with the check inside it when it is. It is no control: the row is the option. */
function Mark({ checked }: { readonly checked: boolean }) {
  return (
    <span className={styles.mark} aria-hidden="true">
      {checked ? <Icon name="check" size={12} /> : null}
    </span>
  );
}

/**
 * One row of the picker's list: the mark of its choice, the glyph of its visual, its label with the values of the dimensions under it, its state in a glyph and a word, and its figure. It takes only plain values and holds no handler of
 * its own (the list has one for every row), so a change of the selection draws only the rows whose own values changed.
 */
export const OptionRow = memo(function OptionRow({
  id,
  index,
  size,
  checked,
  active,
  label,
  values,
  stateLabel,
  stateRole,
  stateQueued,
  stateRefinement,
  note,
  figure,
  visual,
  rowId,
  menu,
}: OptionRowProps) {
  return (
    <div
      {...dataAttributes(
        tip(note === undefined || stateLabel === undefined ? note : `${stateLabel}: ${note}`),
      )}
      {...dataAttributes(menu === undefined ? {} : menuTrigger(menu, rowId, 'context'))}
      id={id}
      role="option"
      className={styles.option}
      data-ov-index={index}
      data-ov-active={active ? '' : undefined}
      data-ov-chosen={active ? '' : undefined}
      aria-selected={checked}
      aria-posinset={index + 1}
      aria-setsize={size}
    >
      <Mark checked={checked} />
      {visual === undefined ? null : (
        <span className={styles.glyph} aria-hidden="true">
          <ResourceGlyph
            visual={visual.visual}
            type={visual.type}
            fallback={fallbackOf(visual)}
            marked={visual.marked}
            size={16}
          />
        </span>
      )}
      <span className={styles.body}>
        <span className={styles.label}>{label}</span>
        {values === '' ? null : <span className={styles.values}>{values}</span>}
      </span>
      {stateLabel === undefined || stateRole === undefined ? null : (
        <span className={styles.state}>
          {stateRole === 'progress' ? (
            <Status role="progress" queued={stateQueued} refinement={stateRefinement}>
              {stateLabel}
            </Status>
          ) : (
            <Status role={stateRole} refinement={stateRefinement}>
              {stateLabel}
            </Status>
          )}
        </span>
      )}
      {figure === undefined ? null : <span className={styles.figure}>{figure}</span>}
    </div>
  );
});

type FacetRowProps = RowProps & { readonly value: string; readonly count: number | undefined };

/** One value of a dimension, with how many rows have it. */
export const FacetRow = memo(function FacetRow({
  id,
  index,
  size,
  checked,
  active,
  value,
  count,
}: FacetRowProps) {
  return (
    <div
      id={id}
      role="option"
      className={styles.option}
      data-ov-index={index}
      data-ov-active={active ? '' : undefined}
      data-ov-chosen={active ? '' : undefined}
      aria-selected={checked}
      aria-posinset={index + 1}
      aria-setsize={size}
    >
      <Mark checked={checked} />
      <span className={styles.body}>
        <span className={styles.label}>{value}</span>
      </span>
      {count === undefined ? null : (
        <span className={styles.facetCount}>
          <Count value={count} />
        </span>
      )}
    </div>
  );
});

const NUMBER = new Intl.NumberFormat('en-US');

type TailProps = {
  /** What the line after the list is: the list is loading, it did not load (and why), the list has no row, or it holds as many as it will and has more. */
  readonly kind: 'loading' | 'failed' | 'failed-more' | 'empty' | 'capped';
  readonly failure: string | undefined;
  readonly shown: number;
  readonly matching: number | undefined;
  readonly onRetry: () => void;
};

/** The line after the list. It is no option and it is outside the listbox, which holds options and nothing else (axe: `aria-required-children`): the text is what a person reads, and a button in it is a button of the dialog. */
export function TailRow({ kind, failure, shown, matching, onRetry }: TailProps) {
  if (kind === 'loading') {
    return (
      <div className={styles.tail} data-ov-kind="loading">
        Loading…
      </div>
    );
  }

  if (kind === 'empty') {
    return (
      <div className={styles.tail} data-ov-kind="empty">
        No matches
      </div>
    );
  }

  if (kind === 'capped') {
    return (
      <div className={styles.tail} data-ov-kind="capped">
        {matching === undefined
          ? `Showing ${NUMBER.format(shown)}, refine the search`
          : `Showing ${NUMBER.format(shown)} of ${NUMBER.format(matching)}, refine the search`}
      </div>
    );
  }

  return (
    <div className={styles.tail} data-ov-kind="failed">
      <span className={styles.failure}>
        {kind === 'failed'
          ? `Could not load the list: ${failure ?? ''}`
          : `Could not load more: ${failure ?? ''}`}
      </span>
      <Button size="compact" onClick={onRetry}>
        Try again
      </Button>
    </div>
  );
}
