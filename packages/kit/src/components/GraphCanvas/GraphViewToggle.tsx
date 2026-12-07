import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { SegmentedControl } from '../SegmentedControl';
import type { GraphView, GraphWords } from './types';
import { wordsOf } from './words';

export type GraphViewToggleProps = {
  readonly view: GraphView;
  readonly onViewChange: (view: GraphView) => void;
  /** The words of the group and its two options, where the caller needs others than the English ones. */
  readonly words?: Partial<Pick<GraphWords, 'viewLabel' | 'viewGraph' | 'viewList'>> | undefined;
} & DataAttributes;

/**
 * The switch between the picture and the list that is its text alternative: "Graph | List", a radio group of two. A host puts it in the toolbar above the canvas and passes its value as the canvas's `view`; the canvas asks
 * for the same change with `L`. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function GraphViewToggle({ view, onViewChange, words, ...rest }: GraphViewToggleProps) {
  const said = wordsOf(words);
  return (
    <SegmentedControl
      {...dataAttributes(rest)}
      label={said.viewLabel}
      value={view}
      onValueChange={onViewChange}
      options={[
        { value: 'graph', label: said.viewGraph, icon: 'network' },
        { value: 'list', label: said.viewList, icon: 'list-ordered' },
      ]}
    />
  );
}
