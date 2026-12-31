import { memo } from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import type { IdentityRef } from '../../shared/identityRef';
import { FacetLabel, type FacetVisual } from '../FacetLabel';
import { Icon } from '../Icon';
import { tip } from '../TooltipHost';
import styles from './ValuePicker.module.css';

type RowProps = {
  /** The id the field's `aria-activedescendant` names. */
  readonly id: string;
  /** The row's place in the list: the delegated handlers of the list read it from the row. */
  readonly index: number;
  /** How many rows the list has, for the rows that are not mounted. */
  readonly size: number;
  readonly label: string;
  readonly description: string | undefined;
  /** Whether the second line is in the code face. Default true. */
  readonly mono?: boolean | undefined;
  /** What stands before the label: a glyph in a hue, or the identity's own image. */
  readonly visual?: FacetVisual | undefined;
  readonly identity?: IdentityRef | undefined;
  /** Why the option cannot be chosen: the row is unavailable, says this in its second line in the place of its description, and has it as its tooltip. */
  readonly reason: string | undefined;
  readonly countLabel?: string | undefined;
  /** The words at the end are not a count but a few words of the option: they give way before the label. */
  readonly meta?: boolean | undefined;
  readonly checkable: boolean;
  /** The list is a list of one choice: the end of every row is a place for a tick, which the chosen row draws, and no row has the box of a list of several. */
  readonly single?: boolean | undefined;
  readonly selected: boolean;
  readonly active: boolean;
  readonly clip?: boolean | undefined;
};

/**
 * One option of the list. It takes only plain values, and holds no handler of its own (the list has one for every row), so a change of the
 * choice renders only the rows whose own values changed: the one that was chosen or left, and the one that was active and the one that is.
 */
export const OptionRow = memo(function OptionRow({
  id,
  index,
  size,
  label,
  description,
  mono = true,
  visual,
  identity,
  reason,
  countLabel,
  meta,
  checkable,
  single,
  selected,
  active,
  clip,
}: RowProps) {
  const detail = reason ?? description;
  return (
    <div
      {...dataAttributes(tip(reason))}
      id={id}
      role="option"
      className={styles.option}
      data-ov-index={index}
      data-ov-checkable={checkable ? '' : undefined}
      data-ov-single={single === true ? '' : undefined}
      data-ov-counted={countLabel === undefined ? undefined : ''}
      data-ov-active={active ? '' : undefined}
      aria-selected={selected}
      aria-disabled={reason === undefined ? undefined : 'true'}
      aria-posinset={index + 1}
      aria-setsize={size}
    >
      <span className={styles.body}>
        <span
          className={styles.label}
          data-ov-part="option-label"
          data-ov-clip={clip ? '' : undefined}
        >
          {visual === undefined && identity === undefined ? (
            label
          ) : (
            <FacetLabel visual={visual} identity={identity}>
              {label}
            </FacetLabel>
          )}
        </span>
        {detail === undefined ? null : (
          <>
            {' '}
            <span
              className={styles.description}
              data-ov-face={mono ? undefined : 'ui'}
              data-ov-clip={clip ? '' : undefined}
            >
              {detail}
            </span>
          </>
        )}
      </span>
      {countLabel === undefined ? null : (
        <>
          {' '}
          <span
            className={styles.count}
            data-ov-part={meta === true ? 'option-meta' : 'option-count'}
            data-ov-clip={meta === true && clip ? '' : undefined}
          >
            {countLabel}
          </span>
        </>
      )}
      {checkable ? (
        <span className={styles.mark} aria-hidden="true">
          {selected ? <Icon name="check" size={12} /> : null}
        </span>
      ) : null}
      {single === true ? (
        <span className={styles.tick} aria-hidden="true">
          {selected ? <Icon name="check" size={12} /> : null}
        </span>
      ) : null}
    </div>
  );
});
