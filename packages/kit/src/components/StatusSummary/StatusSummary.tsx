import { Fragment, useId, type ReactElement } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { BadgeFromSpec, type BadgeProps } from '../Badge/Badge';
import { Status, type StatusRefinement, type StatusRole } from '../Status';
import { tip } from '../TooltipHost';
import styles from './StatusSummary.module.css';

/** The state a value or a text carries, by the roles of the design: it colours the item with the kit's state colours. The words still say what it is. */
export type StatusSummaryTone = 'success' | 'warning' | 'error' | 'info' | 'muted';

export type StatusSummaryItem =
  /** A `Status`: the glyph of its role and the platform's word. `queued` goes only with the role `progress`. */
  | {
      readonly status: {
        readonly role: StatusRole;
        readonly label: string;
        readonly queued?: boolean | undefined;
        readonly refinement?: StatusRefinement | undefined;
      };
    }
  /** A bold value and what it counts: "3/3 ready". A `detail` (one sentence) is the tip of the value and its description, for what the value does not say alone (a count of "5+" says a limit cut it). */
  | {
      readonly value: string;
      readonly label?: string | undefined;
      readonly tone?: StatusSummaryTone | undefined;
      readonly detail?: string | undefined;
    }
  /** A plain fact: "up to date". */
  | { readonly text: string; readonly tone?: StatusSummaryTone | undefined }
  /** A `Badge`: a glyph or a count with a name and a tip and no words of its own ("250+", a clock). The line draws no sentence for a state the badge can show. */
  | { readonly badge: BadgeProps };

export type StatusSummaryProps = {
  /** Names the group ("orders-api status"). */
  readonly label: string;
  readonly items: readonly StatusSummaryItem[];
} & DataAttributes;

type ValueData = Extract<StatusSummaryItem, { readonly value: string }>;

/** A value and what it counts. With a `detail` it has a tip, is a Tab stop so that a keyboard shows the tip, and is described by the detail. */
function ValueItem({ item }: { readonly item: ValueData }) {
  const descriptionId = useId();
  const detail = item.detail?.trim();
  const described = detail === undefined || detail === '' ? undefined : detail;
  return (
    <>
      <span
        {...dataAttributes(tip(described))}
        className={styles.item}
        tabIndex={described === undefined ? undefined : 0}
        data-ov-tip-target={described === undefined ? undefined : ''}
        aria-describedby={described === undefined ? undefined : descriptionId}
        data-ov-part="item"
        data-ov-kind="value"
        data-ov-tone={item.tone}
      >
        <b>{item.value}</b>
        {item.label === undefined || item.label === '' ? null : ` ${item.label}`}
      </span>
      {described === undefined ? null : (
        <span id={descriptionId} hidden>
          {described}
        </span>
      )}
    </>
  );
}

function itemOf(item: StatusSummaryItem): ReactElement {
  if ('status' in item) {
    const { role, label, queued, refinement } = item.status;
    return (
      <span className={styles.item} data-ov-part="item" data-ov-kind="status">
        {role === 'progress' ? (
          <Status role="progress" queued={queued} refinement={refinement}>
            {label}
          </Status>
        ) : (
          <Status role={role} refinement={refinement}>
            {label}
          </Status>
        )}
      </span>
    );
  }

  if ('badge' in item) {
    return (
      <span className={styles.item} data-ov-part="item" data-ov-kind="badge">
        <BadgeFromSpec badge={item.badge} />
      </span>
    );
  }

  if ('value' in item) {
    return <ValueItem item={item} />;
  }

  return (
    <span className={styles.item} data-ov-part="item" data-ov-kind="text" data-ov-tone={item.tone}>
      {item.text}
    </span>
  );
}

/**
 * A compact line of statuses, values and facts: "Available · 3/3 ready · up to date". Its parts are a status, a bold value with
 * what it counts, and plain text, in the order given, with a muted dot between them that assistive technology skips. It is 24 px high
 * at least, wraps when the line is long, and is a group named by the caller. A tone colours a value or a text; the words still say what
 * it is. With no items it draws nothing. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Status & feedback
 * @icon circle-dashed-check
 */
export function StatusSummary({ label, items, ...rest }: StatusSummaryProps): ReactElement | null {
  if (items.length === 0) {
    return null;
  }

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role="group"
      aria-label={label}
      data-ov-part="status-summary"
    >
      {items.map((item, index) => (
        // The items are a list the caller gives in order and never reorders: the position is the identity.
        <Fragment key={index}>
          {index === 0 ? null : (
            <span className={styles.separator} data-ov-part="separator" aria-hidden="true">
              ·
            </span>
          )}
          {itemOf(item)}
        </Fragment>
      ))}
    </div>
  );
}
