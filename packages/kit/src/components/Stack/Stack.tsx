import type { ReactNode } from 'react';
import type { SpacingStep } from '../../generated/tokenNames';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './Stack.module.css';

export type StackDirection = 'column' | 'row';
export type StackAlign = 'start' | 'center' | 'end' | 'stretch' | 'baseline';
export type StackJustify = 'start' | 'center' | 'end' | 'between';

export type StackProps = {
  readonly direction?: StackDirection;
  /** Space between children, one step of the closed spacing scale. */
  readonly gap?: SpacingStep;
  /** Space inside the stack on every side, one step of the closed spacing scale. */
  readonly pad?: SpacingStep;
  /**
   * How far the stack reaches past its container's content edge on both inline sides, one step of the closed spacing scale. For rows whose own padding carries
   * the content edge: with their padding equal to the step, their text stands on the edge and their hover fill reaches past it.
   */
  readonly bleed?: SpacingStep;
  /** Alignment on the cross axis. */
  readonly align?: StackAlign;
  /** Distribution on the main axis. */
  readonly justify?: StackJustify;
  readonly children?: ReactNode;
} & DataAttributes;

/**
 * A flex container with typed layout props. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Layout
 * @icon square-stack
 */
export function Stack({
  direction = 'column',
  gap,
  pad,
  bleed,
  align,
  justify,
  children,
  ...rest
}: StackProps) {
  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-direction={direction}
      data-ov-gap={gap}
      data-ov-pad={pad}
      data-ov-bleed={bleed}
      data-ov-align={align}
      data-ov-justify={justify}
    >
      {children}
    </div>
  );
}
