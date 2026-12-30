import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IconName } from '../Icon';
import { SegmentedControl } from '../SegmentedControl';

/** One layout of a page. */
export type LayoutOption<Value extends string = string> = {
  /** What the control's value is while this layout is on. */
  readonly value: Value;
  /** One noun that says what the layout shows ("Cards", "Table"). It is the option's name, drawn or not. */
  readonly label: string;
  readonly icon: IconName;
  /** One sentence of what the layout shows, in the option's tip after its name. */
  readonly hint?: string | undefined;
};

export type LayoutSwitchProps<Value extends string = string> = {
  /** The page's name: the group is "Layout of <page>". */
  readonly page: string;
  /** In the order they are drawn; the first is the page's default. */
  readonly layouts: ReadonlyArray<LayoutOption<Value>>;
  /** The layout that is on. The caller owns it and keeps it. */
  readonly value: Value;
  readonly onValueChange: (value: Value) => void;
} & DataAttributes;

/**
 * The switch between the layouts of one page: a `SegmentedControl` of a glyph and a word for each, one Tab stop, changed at once by the arrows. Under 620 px of the width of its nearest size container only the glyphs are drawn, and each
 * option keeps its name and its tip: give the page, or the row the switch stands in, `container-type: inline-size`. It belongs at the end of the page's tab row, or before the page's commands where there are no tabs.
 * It keeps nothing. For a choice of what a section shows, rather than how a whole page is arranged, use `SegmentedControl`. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Inputs
 * @icon layout-grid
 */
export function LayoutSwitch<Value extends string>({
  page,
  layouts,
  value,
  onValueChange,
  ...rest
}: LayoutSwitchProps<Value>) {
  // Every start of the window pays for the kit's bytes, and the compiler's cache here is larger than the part: it has nothing costly to keep.
  'use no memo';
  return (
    <SegmentedControl
      {...dataAttributes(rest)}
      data-ov-layout-switch=""
      label={`Layout of ${page}`}
      options={layouts.map(({ value: option, label, icon, hint }) => ({
        value: option,
        label,
        icon,
        tip: hint === undefined ? label : `${label}. ${hint}`,
      }))}
      value={value}
      onValueChange={onValueChange}
    />
  );
}
