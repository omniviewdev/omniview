import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import styles from './StaleIndicator.module.css';

/**
 * How long what a page shows must stay out of date before the page says so. A page changing (another page of the same list, a Refresh, a resynchronisation after a reconnect) is out of date for a moment on its way to being current,
 * and an indicator that appeared with each of those would flash. Ten seconds is longer than such a change takes (a list of a thousand objects was read again in about four seconds on a busy machine) and shorter than the 30 s a page
 * waits for a Refresh: past it the person is looking at rows that are not catching up, and is told.
 */
export const STALE_GRACE_MS = 10_000;

export type StaleIndicatorProps = {
  /** What it says, as its accessible name and as its tip: what may be out of date and what to do about it ("Items may be out of date. Showing the last results received. Refresh to update."). It is never drawn. */
  readonly label: string;
  /** One sentence for assistive technology only: what a screen reader reads after the name. It is never drawn and never in the tip, which is then the name alone (a tip is a name). */
  readonly description?: string | undefined;
  /** How long it must stay mounted before it appears, in milliseconds: `STALE_GRACE_MS` when absent. `0` draws it at once, for a caller that already knows how long the data has been out of date. */
  readonly graceMs?: number | undefined;
} & DataAttributes;

/** What Tab stops on among the neighbours of the mark. A control that is unavailable for a reason (`aria-disabled`) is still a stop. */
const STOPS =
  'a[href], button:not(:disabled), input:not(:disabled):not([type="hidden"]), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex^="-"])';

/** The control that takes the focus when the mark goes: the next one in its container, else the one before it. */
function neighbour(mark: HTMLElement): HTMLElement | undefined {
  for (const side of ['nextElementSibling', 'previousElementSibling'] as const) {
    for (let sibling = mark[side]; sibling !== null; sibling = sibling[side]) {
      if (sibling instanceof HTMLElement && sibling.matches(STOPS)) {
        return sibling;
      }
    }
  }

  return undefined;
}

/**
 * The mark that what a page shows may be out of date: the warning glyph alone (design 13 SR1: stale is the `attention` role), named and explained by its label, which the window's tooltip shows. It is not a command and draws no
 * text. It appears once it has stayed mounted for `graceMs` and disappears with the element, so a caller draws it for as long as the data is out of date and nothing more; a data change that is over before the grace is never seen.
 * The page's rows are never replaced by it. It is a Tab stop so that a keyboard can show its tip; when it goes while it holds the focus, the focus passes to the control after it (in a page header, Refresh), never to the document.
 * It is not a live region: a glyph that appears is not announced, so the page says its label once in its own status (the page header's operation slot is announced the same way). Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Status & feedback
 * @icon clock
 */
export function StaleIndicator({
  label,
  description,
  graceMs = STALE_GRACE_MS,
  ...rest
}: StaleIndicatorProps) {
  if (label.trim() === '') {
    throw new TypeError('StaleIndicator needs a label: a glyph with no name tells no one anything');
  }

  const [elapsed, setElapsed] = useState(graceMs <= 0);
  const mark = useRef<HTMLSpanElement>(null);
  const descriptionId = useId();
  useEffect(() => {
    if (elapsed) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setElapsed(true);
    }, graceMs);
    return () => {
      clearTimeout(timer);
    };
  }, [elapsed, graceMs]);

  // The cleanup runs before the element leaves the document, so it still holds the focus it had.
  useLayoutEffect(() => {
    const element = mark.current;
    if (element === null) {
      return;
    }

    return () => {
      if (element.ownerDocument.activeElement === element) {
        neighbour(element)?.focus({ preventScroll: true });
      }
    };
  }, [elapsed]);

  if (!elapsed) {
    return null;
  }

  const explanation = description?.trim() ?? '';
  return (
    <>
      <span
        {...dataAttributes(rest)}
        className={statusPaintClass(styles.root, 'attention')}
        data-ov-role="attention"
        ref={mark}
        role="img"
        aria-label={label}
        aria-describedby={explanation === '' ? undefined : descriptionId}
        data-ov-tip={label}
        tabIndex={0}
        data-ov-tip-target=""
      >
        <StatusGlyph role="attention" />
      </span>
      {explanation === '' ? null : (
        <span id={descriptionId} hidden>
          {explanation}
        </span>
      )}
    </>
  );
}
