import type { ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import reveal from '../../shared/reveal.module.css';

export type PendingProps = {
  /** The indicator: a word ("Reading connections…") or a `Status`. */
  readonly children: ReactNode;
} & DataAttributes;

/**
 * An indicator that is mere text or a `Status`, shown by the stylesheet 250 ms after it mounts with a 150 ms fade (at 250 ms with no fade under reduced motion), so a load that is
 * fast never flashes it. It is in the page from the start and costs no state, no timer and no render; use `usePendingVisible` where the wait has an end that decides whether it
 * shows at all. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Status & feedback
 * @icon loader-circle
 */
export function Pending({ children, ...rest }: PendingProps) {
  return (
    <span {...dataAttributes(rest)} className={reveal.reveal} data-ov-part="pending">
      {children}
    </span>
  );
}
