import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IconName } from '../Icon';
import { SegmentedControl } from '../SegmentedControl';
import type { GraphView } from './types';
import { WORDS } from './words';

export type GraphViewToggleProps = {
  readonly view: GraphView;
  readonly onViewChange: (view: GraphView) => void;
  /** The name of the group: what the two options switch ("View"). */
  readonly label: string;
  /** Use glyphs alone, with the same names as tips. */
  readonly compact?: boolean | undefined;
} & DataAttributes;

/** Keep the same keys and names when a narrow toolbar switches to glyphs. */
export function graphChoices<Value extends string>(options: ReadonlyArray<{ readonly value: Value; readonly label: string; readonly icon: IconName }>) {
  return {
    full: options,
    compact: options.map(({ value, label, icon }) => ({ value, icon, tip: label })),
  };
}

const VIEWS = graphChoices([
  { value: 'graph', label: WORDS.viewGraph, icon: 'network' },
  { value: 'list', label: WORDS.viewList, icon: 'list-ordered' },
]);

/**
 * The switch between the picture and its text alternative: "Graph | List". `GraphControls` includes this radio group when the caller offers a view change.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function GraphViewToggle({ view, onViewChange, label, compact = false, ...rest }: GraphViewToggleProps) {
  return <SegmentedControl {...dataAttributes(rest)} label={label} value={view} onValueChange={onViewChange} options={compact ? VIEWS.compact : VIEWS.full} />;
}
