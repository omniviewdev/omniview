import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { IconButton } from '../IconButton';
import { RovingGroup } from '../RovingGroup';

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
  /** Where the graph can be opened instead (the caller's command, in the caller's words): a fourth tool. */
  readonly openElsewhere?: { readonly label: string; readonly onOpen: () => void } | undefined;
  /** A narrow canvas has room for one tool: fit, and the command that opens elsewhere. The zoom tools drop out (the wheel, the pinch and the keys zoom). */
  readonly compact?: boolean | undefined;
} & DataAttributes;

/**
 * The tools of a graph viewer, in a column: zoom in, zoom out, fit and tidy, and a command that opens the graph elsewhere when the caller has one. They are one Tab stop (a toolbar: the arrows move between them), and each is an
 * `IconButton` named in the caller's words. The part calls back and keeps no state; `GraphCanvas` wires them to its viewport. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function GraphControls({ label, zoomInLabel, zoomOutLabel, fitLabel, onZoomIn, onZoomOut, onFit, offered = false, openElsewhere, compact = false, ...rest }: GraphControlsProps) {
  return (
    <RovingGroup {...dataAttributes(rest)} label={label} role="toolbar" kind="column" gap={4}>
      {compact ? null : <IconButton icon="plus" label={zoomInLabel} onClick={onZoomIn} />}
      {compact ? null : <IconButton icon="minus" label={zoomOutLabel} onClick={onZoomOut} />}
      <IconButton icon="scaling" label={fitLabel} variant={offered ? 'primary' : 'secondary'} data-ov-offered={offered ? 'true' : undefined} onClick={onFit} />
      {openElsewhere === undefined ? null : <IconButton icon="external-link" label={openElsewhere.label} onClick={openElsewhere.onOpen} />}
    </RovingGroup>
  );
}
