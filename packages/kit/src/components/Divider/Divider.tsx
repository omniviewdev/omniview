import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './Divider.module.css';

export type DividerProps = {
  /**
   * How far the line runs past its container's inline padding (`--ov-page-pad`): `end` cancels the padding at the end edge, so the line reaches the edge of the pane,
   * `both` cancels it at both edges, `none` stops at the content box. Default `none`. Horizontal only.
   */
  readonly bleed?: 'none' | 'end' | 'both' | undefined;
  /** How many steps of the indentation scale (`--ov-indent-step`) the line starts after its start edge: the depth of the rows it separates. Default 0. Horizontal only. */
  readonly inset?: 0 | 1 | 2 | undefined;
  /** `horizontal` separates rows (an `hr`), `vertical` separates items of a line. Default `horizontal`. */
  readonly orientation?: 'horizontal' | 'vertical' | undefined;
} & DataAttributes;

/**
 * A one-pixel line in the subtle border colour. Horizontal it is an `hr` that can run to the edge of a padded pane (`bleed`) and start at a depth of the indentation
 * scale (`inset`); vertical it is a separator of the items on a line. The container that pads its content by `--ov-page-pad` owns the padding the line cancels.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Layout
 * @icon minus
 */
export function Divider({
  bleed = 'none',
  inset = 0,
  orientation = 'horizontal',
  ...rest
}: DividerProps) {
  if (orientation === 'vertical') {
    return (
      <div
        {...dataAttributes(rest)}
        className={styles.root}
        role="separator"
        aria-orientation="vertical"
        data-ov-part="divider"
        data-ov-orientation="vertical"
      />
    );
  }

  return (
    <hr
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="divider"
      data-ov-orientation="horizontal"
      data-ov-bleed={bleed === 'none' ? undefined : bleed}
      data-ov-inset={inset === 0 ? undefined : inset}
    />
  );
}
