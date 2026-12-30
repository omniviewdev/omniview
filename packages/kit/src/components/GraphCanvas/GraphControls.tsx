import type { ReactElement } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { IconButton } from '../IconButton';
import { RovingGroup } from '../RovingGroup';
import { SegmentedControl } from '../SegmentedControl';
import { tip } from '../TooltipHost';
import styles from './GraphControls.module.css';
import { graphChoices, GraphViewToggle, LAYOUTS } from './GraphViewToggle';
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
  /** Emphasise Fit when the drawing has outgrown the view. In rings, Fit also tidies. */
  readonly offered?: boolean | undefined;
  /** Close gaps and make room for waiting nodes in the current flow order. */
  readonly onTidy?: (() => void) | undefined;
  /** Draw the flow again from scratch. */
  readonly onRearrange?: (() => void) | undefined;
  /** Holes and waiting nodes per drawn node. Above 0.15, a dot suggests Tidy. */
  readonly score?: number | undefined;
  /** A narrow canvas uses glyphs for the choices and keeps the layout commands and fit. The wheel, pinch and keys still zoom. */
  readonly compact?: boolean | undefined;
} & Pick<
  GraphCanvasReady,
  | 'layout'
  | 'onLayoutChange'
  | 'direction'
  | 'onDirectionChange'
  | 'view'
  | 'onViewChange'
  | 'openElsewhere'
> &
  DataAttributes;

const DIRECTIONS = graphChoices([
  { value: 'right', label: WORDS.directionRight, icon: 'arrow-right' },
  { value: 'down', label: WORDS.directionDown, icon: 'arrow-down' },
]);

/**
 * One toolbar for the graph and its text alternative. Tab reaches each offered choice and the commands as a group. Arrows choose a radio option or move between commands.
 * The caller owns each value. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function GraphControls(props: GraphControlsProps) {
  return <GraphToolbar controls={props} />;
}

/** Only the canvas has a drawing to choose outlines from. Keep that command in the same keyboard group. */
export function GraphToolbar({
  controls,
  boundaryPicker,
}: {
  readonly controls: GraphControlsProps;
  readonly boundaryPicker?: ReactElement | undefined;
}) {
  const {
    label,
    zoomInLabel,
    zoomOutLabel,
    fitLabel,
    onZoomIn,
    onZoomOut,
    onFit,
    offered = false,
    onTidy,
    onRearrange,
    score = 0,
    openElsewhere,
    compact = false,
    layout = 'rings',
    onLayoutChange,
    direction = 'right',
    onDirectionChange,
    view = 'graph',
    onViewChange,
    ...rest
  } = controls;
  const graph = view === 'graph';
  const flow = graph && layout === 'flow';
  if (!graph && onViewChange === undefined && openElsewhere === undefined) {
    return null;
  }

  return (
    <div className={styles.surface} data-ov-area="floating">
      <RovingGroup
        {...dataAttributes(rest)}
        label={label}
        role="toolbar"
        align="center"
        gap={4}
        wrap
      >
        {graph && onLayoutChange !== undefined ? (
          <SegmentedControl
            label={WORDS.layout}
            value={layout}
            onValueChange={onLayoutChange}
            options={compact ? LAYOUTS.compact : LAYOUTS.full}
          />
        ) : null}
        {boundaryPicker}
        {flow && onDirectionChange !== undefined ? (
          <SegmentedControl
            label={WORDS.direction}
            value={direction}
            onValueChange={onDirectionChange}
            options={compact ? DIRECTIONS.compact : DIRECTIONS.full}
          />
        ) : null}
        {flow && (onTidy !== undefined || onRearrange !== undefined) ? (
          <div className={styles.arrange}>
            {onTidy === undefined ? null : (
              <IconButton
                {...dataAttributes(tip(WORDS.tidy))}
                icon="layout-grid"
                label={WORDS.tidy}
                data-ov-offered={score > 0.15 ? 'true' : undefined}
                onClick={onTidy}
              />
            )}
            {onRearrange === undefined ? null : (
              <IconButton
                {...dataAttributes(tip(WORDS.rearrange))}
                icon="refresh"
                label={WORDS.rearrange}
                onClick={onRearrange}
              />
            )}
          </div>
        ) : null}
        {graph || openElsewhere !== undefined ? (
          <div className={styles.commands}>
            {graph && !compact ? (
              <IconButton
                {...dataAttributes(tip(zoomInLabel))}
                icon="plus"
                label={zoomInLabel}
                onClick={onZoomIn}
              />
            ) : null}
            {graph && !compact ? (
              <IconButton
                {...dataAttributes(tip(zoomOutLabel))}
                icon="minus"
                label={zoomOutLabel}
                onClick={onZoomOut}
              />
            ) : null}
            {graph ? (
              <IconButton
                {...dataAttributes(tip(fitLabel))}
                icon="scaling"
                label={fitLabel}
                variant={offered ? 'primary' : 'secondary'}
                data-ov-offered={offered ? 'true' : undefined}
                onClick={onFit}
              />
            ) : null}
            {openElsewhere === undefined ? null : (
              <IconButton
                {...dataAttributes(tip(openElsewhere.label))}
                icon="external-link"
                label={openElsewhere.label}
                onClick={openElsewhere.onOpen}
              />
            )}
          </div>
        ) : null}
        {onViewChange === undefined ? null : (
          <GraphViewToggle
            label={WORDS.view}
            view={view}
            onViewChange={onViewChange}
            compact={compact}
          />
        )}
      </RovingGroup>
    </div>
  );
}
