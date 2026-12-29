import type { ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import { Popover, type PopoverWidth } from '../Popover';
import { tip } from '../TooltipHost';
import styles from './Guide.module.css';

export type GuideProps = {
  /** The accessible name of the button and of the panel, and the button's tip: a name, not a sentence (`About this view`). */
  readonly label: string;
  /** The panel's width: narrow (280 px), standard (360 px) or wide (480 px, the default: a row is a glyph and a sentence). */
  readonly width?: PopoverWidth | undefined;
  /** The edge of the button the panel lines up with: its end by default, since a guide's button is the last of a toolbar. */
  readonly align?: 'start' | 'end' | undefined;
  /** What the panel holds: `GuideHeading`, `GuideRow` and `GuideNote`. It is drawn only while the panel is open. */
  readonly children?: ReactNode;
} & DataAttributes;

/**
 * The one details popover of a surface: the small `i` at the end of its toolbar, and behind it the words the surface does not carry (what each glyph and hatch means, what a limit is, what is not known and why), for the person who wants
 * the explanation and nobody else. A surface has one: the page keeps its sentences out of sight and out of the way, here and in the tips and accessible names of its marks. The button is a `Popover` trigger, so the panel is a named dialog in
 * the top layer, the focus moves into it, and Escape gives the focus back. Props are closed: no `className`, no `style`; `data-*` goes to the button.
 * @category Overlays
 * @icon info
 */
export function Guide({ label, width = 'wide', align = 'end', children, ...rest }: GuideProps) {
  return (
    <Popover
      {...dataAttributes(rest)}
      {...dataAttributes(tip(label))}
      label={label}
      face={<Icon name="info" />}
      width={width}
      align={align}
    >
      <div className={styles.body} data-ov-part="guide">
        {children}
      </div>
    </Popover>
  );
}

/** A heading over the rows that follow it: a name of at most three words. */
export function GuideHeading({ children }: { readonly children: string }) {
  return (
    <p className={styles.heading} data-ov-part="guide-heading">
      {children}
    </p>
  );
}

export type GuideRowProps = {
  /** What the row explains, drawn: a glyph, a drawn sample or a `Badge` that is not a Tab stop. It is hidden from assistive technology, because the sentence beside it says the same. */
  readonly mark: ReactNode;
  /** What it means, in a sentence. */
  readonly children: string;
};

/** One thing the surface draws and what it means: a mark in a column of its own, and the sentence that says it. */
export function GuideRow({ mark, children }: GuideRowProps) {
  return (
    <div className={styles.row} data-ov-part="guide-row">
      <span className={styles.mark} aria-hidden="true">
        {mark}
      </span>
      <span className={styles.text}>{children}</span>
    </div>
  );
}

/** A sentence with no mark: how something works. Muted, under the rows it belongs to. */
export function GuideNote({ children }: { readonly children: string }) {
  return (
    <p className={styles.note} data-ov-part="guide-note">
      {children}
    </p>
  );
}
