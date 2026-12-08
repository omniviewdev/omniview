import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { SegmentedControl } from '../SegmentedControl';
import type { GraphView } from './types';
import { WORDS } from './words';

export type GraphViewToggleProps = {
  readonly view: GraphView;
  readonly onViewChange: (view: GraphView) => void;
  /** The name of the group: what the two options switch ("View"). */
  readonly label: string;
} & DataAttributes;

/**
 * The switch between the picture and the list that is its text alternative: "Graph | List", a radio group of two. A host puts it in the toolbar above the canvas and passes its value as the canvas's `view`; the canvas asks
 * for the same change with `L`. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function GraphViewToggle({ view, onViewChange, label, ...rest }: GraphViewToggleProps) {
  return (
    <SegmentedControl
      {...dataAttributes(rest)}
      label={label}
      value={view}
      onValueChange={onViewChange}
      options={[
        { value: 'graph', label: WORDS.viewGraph, icon: 'network' },
        { value: 'list', label: WORDS.viewList, icon: 'list-ordered' },
      ]}
    />
  );
}
