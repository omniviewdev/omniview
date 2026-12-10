import { useContext, useEffect } from 'react';
import type { DiffEditorProps } from '../CodeEditor/editorState';
import { EditorPlaceholder } from '../CodeEditor/EditorStatus';
import { useEditorSurface } from '../CodeEditor/useEditorSurface';
import { EditorWorkspace, EditorWorkspaceContext, type EditorViewOption } from '../EditorWorkspace/EditorWorkspace';
import styles from '../CodeEditor/Editor.module.css';

const reviewView: readonly EditorViewOption[] = [{ value: 'review', label: 'Review changes' }];

function DiffSurface({ input: props }: { readonly input: DiffEditorProps }) {
  const { container, phase } = useEditorSurface('review', props, (runtime, node, scope, notify) => runtime.createDiff(node, scope, notify));
  const { onComparisonChange } = props;
  useEffect(() => {
    if (phase === 'error') {
      onComparisonChange?.('unavailable');
    }
  }, [onComparisonChange, phase]);
  return (
    <div className={styles.surface}>
      <div ref={container} className={styles.viewport} aria-busy={phase === 'loading'} data-ov-editor-diff="" data-ov-selectable="" />
      <EditorPlaceholder phase={phase} kind="comparison" />
    </div>
  );
}

/** A comparison with inline and split layouts and keyboard-accessible change navigation. The baseline is always read-only. */
export function DiffEditor(props: DiffEditorProps) {
  const workspace = useContext(EditorWorkspaceContext);
  return workspace ? <DiffSurface input={props} /> : (
    <EditorWorkspace view="review" views={reviewView} onViewChange={() => undefined} identity={props.accessibleLabel}>
      <DiffSurface input={props} />
    </EditorWorkspace>
  );
}
