import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { IconButton } from '../IconButton';
import { RovingGroup } from '../RovingGroup';
import { SegmentedControl } from '../SegmentedControl';
import { tip } from '../TooltipHost';
import styles from './GraphControls.module.css';
import { graphChoices, GraphViewToggle } from './GraphViewToggle';
import type { GraphCanvasReady } from './types';
import { WORDS } from './words';

export type GraphControlsProps = {
  /** The name of the group of tools. */
  readonly label: string;
  readonly zoomInLabel: string;
  readonly zoomOutLabel: string;
  readonly fitLabel: string;
  readonly onZoomIn: () => void;
  readonly onZoomOut: () => void;
  readonly onFit: () => void;
  /** The fit tool is the call to action: the picture has outgrown the view or drifted from a whole layout, and pressing it fits and tidies. The tool is the same glyph with the same name; only its weight changes. */
  readonly offered?: boolean | undefined;
  /** A narrow canvas uses glyphs for the choices and keeps fit. The wheel, pinch and keys still zoom. */
  readonly compact?: boolean | undefined;
} & Pick<GraphCanvasReady, 'layout' | 'onLayoutChange' | 'direction' | 'onDirectionChange' | 'view' | 'onViewChange' | 'openElsewhere'> & DataAttributes;

const LAYOUTS = graphChoices([
  { value: 'rings', label: WORDS.layoutRings, icon: 'target' },
  { value: 'flow', label: WORDS.layoutFlow, icon: 'workflow' },
]);

const DIRECTIONS = graphChoices([
  { value: 'right', label: WORDS.directionRight, icon: 'arrow-right' },
  { value: 'down', label: WORDS.directionDown, icon: 'arrow-down' },
]);

/**
 * One toolbar for the graph and its text alternative. Tab reaches each offered choice and the commands as a group. Arrows choose a radio option or move between commands.
 * The caller owns each value. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function GraphControls({
  label, zoomInLabel, zoomOutLabel, fitLabel, onZoomIn, onZoomOut, onFit, offered = false, openElsewhere, compact = false,
  layout = 'rings', onLayoutChange, direction = 'right', onDirectionChange, view = 'graph', onViewChange, ...rest
}: GraphControlsProps) {
  const graph = view === 'graph';
  if (!graph && onViewChange === undefined && openElsewhere === undefined) {
    return null;
  }

  return (
    <div className={styles.surface}>
      <RovingGroup {...dataAttributes(rest)} label={label} role="toolbar" align="center" gap={4} wrap>
        {graph && onLayoutChange !== undefined ? (
          <SegmentedControl label={WORDS.layout} value={layout} onValueChange={onLayoutChange} options={compact ? LAYOUTS.compact : LAYOUTS.full} />
        ) : null}
        {graph && layout === 'flow' && onDirectionChange !== undefined ? (
          <SegmentedControl label={WORDS.direction} value={direction} onValueChange={onDirectionChange} options={compact ? DIRECTIONS.compact : DIRECTIONS.full} />
        ) : null}
        {graph || openElsewhere !== undefined ? (
          <div className={styles.commands}>
            {graph && !compact ? <IconButton {...dataAttributes(tip(zoomInLabel))} icon="plus" label={zoomInLabel} onClick={onZoomIn} /> : null}
            {graph && !compact ? <IconButton {...dataAttributes(tip(zoomOutLabel))} icon="minus" label={zoomOutLabel} onClick={onZoomOut} /> : null}
            {graph ? <IconButton {...dataAttributes(tip(fitLabel))} icon="scaling" label={fitLabel} variant={offered ? 'primary' : 'secondary'} data-ov-offered={offered ? 'true' : undefined} onClick={onFit} /> : null}
            {openElsewhere === undefined ? null : <IconButton {...dataAttributes(tip(openElsewhere.label))} icon="external-link" label={openElsewhere.label} onClick={openElsewhere.onOpen} />}
          </div>
        ) : null}
        {onViewChange === undefined ? null : <GraphViewToggle label={WORDS.view} view={view} onViewChange={onViewChange} compact={compact} />}
      </RovingGroup>
    </div>
  );
}
