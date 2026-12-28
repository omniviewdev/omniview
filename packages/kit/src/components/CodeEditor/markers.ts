import { editor, MarkerSeverity } from 'monaco-editor/esm/vs/editor/editor.api.js';
import type { CodeEditorMarker, CodeEditorProps } from './editorState';

// The markers a caller supplies: problems it found in the text, drawn in it and listed in the problem navigator. The editor keeps the markers of each owner apart, so the schema's own are never touched.

const OWNER = 'ov-caller-markers';

const SEVERITY = {
  error: MarkerSeverity.Error,
  warning: MarkerSeverity.Warning,
  info: MarkerSeverity.Info,
} as const;

/** Whether the editor draws validation decorations and a problem navigator: when it is asked to, and by default when a schema or markers are supplied. */
export const diagnosticsOf = (
  props: Pick<CodeEditorProps, 'diagnostics' | 'schema' | 'markers'>,
): boolean => props.diagnostics ?? (props.schema !== undefined || props.markers !== undefined);

/** What the editor is given for the markers: one with no end covers the unit it starts at. */
export function dataOf(markers: readonly CodeEditorMarker[]): editor.IMarkerData[] {
  return markers.map((marker) => ({
    severity: SEVERITY[marker.severity],
    message: marker.message,
    startLineNumber: marker.startLineNumber,
    startColumn: marker.startColumn,
    endLineNumber: marker.endLineNumber ?? marker.startLineNumber,
    endColumn: marker.endColumn ?? marker.startColumn + 1,
  }));
}

/** Draws the markers in a model in place of the ones drawn before; none draws none. */
export function drawMarkers(
  model: editor.ITextModel,
  markers: readonly CodeEditorMarker[] | undefined,
): void {
  editor.setModelMarkers(model, OWNER, markers === undefined ? [] : dataOf(markers));
}
