import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IconName } from '../Icon';
import { SegmentedControl } from '../SegmentedControl';
import { Select } from '../Select';
import { Text } from '../Text';
import styles from './GraphViewToggle.module.css';
import type { GraphLayoutKind, GraphView } from './types';
import { WORDS } from './words';

/** A choice supplied by the surface. Values identify options; labels are what the user sees. */
export type GraphChoice = {
  readonly value: string;
  readonly options: ReadonlyArray<{ readonly value: string; readonly label: string }>;
  readonly onValueChange: (value: string) => void;
};

/**
 * The layout and the choices that shape a structured drawing, owned by the surface that draws it. The part knows no lens and no grouping: the caller names each option and reports what the person chose.
 * A choice with no options is not offered. Lens and grouping apply to `flow` only, so they are offered only while it is the layout.
 */
export type GraphStructureControls = {
  readonly layout: GraphLayoutKind | 'flow';
  readonly onLayoutChange: (layout: GraphStructureControls['layout']) => void;
  readonly lens?: GraphChoice | undefined;
  readonly groupBy?: GraphChoice | undefined;
};

export type GraphViewToggleProps = {
  readonly view: GraphView;
  readonly onViewChange: (view: GraphView) => void;
  /** The name of the group: what the two options switch ("View"). */
  readonly label: string;
  /** Use glyphs alone, with the same names as tips. */
  readonly compact?: boolean | undefined;
  /** Offer Rings and Structure beside the view switch. Only Structure offers a lens and grouping. */
  readonly structure?: GraphStructureControls | undefined;
} & DataAttributes;

/** Keep the same keys and names when a narrow toolbar switches to glyphs. */
export function graphChoices<Value extends string>(
  options: ReadonlyArray<{
    readonly value: Value;
    readonly label: string;
    readonly icon: IconName;
  }>,
) {
  return {
    full: options,
    compact: options.map(({ value, label, icon }) => ({ value, icon, tip: label })),
  };
}

const VIEWS = graphChoices([
  { value: 'graph', label: WORDS.viewGraph, icon: 'network' },
  { value: 'list', label: WORDS.viewList, icon: 'list-ordered' },
]);

/** The layouts a surface can offer. The canvas's own toolbar uses the same two when it is asked to offer a layout choice. */
export const LAYOUTS = graphChoices([
  { value: 'rings', label: WORDS.layoutRings, icon: 'target' },
  { value: 'flow', label: WORDS.layoutStructure, icon: 'workflow' },
]);

function Choice({
  label,
  choice,
}: {
  readonly label: string;
  readonly choice: GraphChoice | undefined;
}) {
  if (choice === undefined || choice.options.length === 0) {
    return null;
  }

  return (
    <label className={styles.choice}>
      <Text variant="caption" tone="muted">
        {label}
      </Text>
      <Select
        label={label}
        options={choice.options}
        value={choice.value}
        onValueChange={choice.onValueChange}
      />
    </label>
  );
}

/**
 * The switch between the picture and its text alternative: "Graph | List". `GraphControls` includes this radio group when the caller offers a view change.
 * A surface that draws a structured graph passes `structure` to put the layout and its choices beside it, and then supplies the canvas the same `view` with `viewToggle="external"`.
 * Each radio group is one Tab stop and arrows choose within it. Props are closed: no `className`, no `style`; `data-*` passes through to the view group.
 */
export function GraphViewToggle({
  view,
  onViewChange,
  label,
  compact = false,
  structure,
  ...rest
}: GraphViewToggleProps) {
  const toggle = (
    <SegmentedControl
      {...dataAttributes(rest)}
      label={label}
      value={view}
      onValueChange={onViewChange}
      options={compact ? VIEWS.compact : VIEWS.full}
    />
  );
  if (structure === undefined) {
    return toggle;
  }

  return (
    <div className={styles.root}>
      {toggle}
      <SegmentedControl
        label={WORDS.layout}
        value={structure.layout}
        onValueChange={structure.onLayoutChange}
        options={compact ? LAYOUTS.compact : LAYOUTS.full}
      />
      {structure.layout === 'flow' ? (
        <>
          <Choice label={WORDS.lens} choice={structure.lens} />
          <Choice label={WORDS.groupBy} choice={structure.groupBy} />
        </>
      ) : null}
    </div>
  );
}
