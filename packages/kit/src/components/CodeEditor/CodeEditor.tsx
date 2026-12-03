import { useContext, useState } from 'react';
import { Button } from '../Button';
import { EditorWorkspace, EditorWorkspaceContext, type EditorViewOption } from '../EditorWorkspace/EditorWorkspace';
import type { CodeEditorProps, EditorProblems } from './editorState';
import { useEditorSurface } from './useEditorSurface';
import styles from './Editor.module.css';

const sourceView: readonly EditorViewOption[] = [{ value: 'source', label: 'Source' }];

function SourceSurface({ input: props }: { readonly input: CodeEditorProps }) {
  const [problems, setProblems] = useState<EditorProblems>();
  const [rejected, setRejected] = useState(false);
  const { container, phase } = useEditorSurface('source', props, (runtime, node, scope, notify) => runtime.createSource(node, scope, notify, (notes, unavailable) => {
    setRejected(unavailable);
    setProblems((previous) => previous?.goToFirst === notes?.goToFirst &&
      previous?.errors === notes?.errors && previous?.warnings === notes?.warnings ? previous : notes);
  }), props.autoFocus);
  const enabled = props.diagnostics ?? props.schema !== undefined;
  const problemCount = problems ? problems.errors + problems.warnings : 0;
  return (
    <div className={styles.surface}>
      <div ref={container} className={styles.viewport} aria-busy={phase === 'loading'} data-ov-editor-input="" data-ov-selectable="" />
      {phase !== 'ready' && (
        <div role={phase === 'error' ? 'alert' : 'status'} className={styles.placeholder}>
          {phase === 'error' ? 'Editor unavailable. Reopen this view to try again.' : 'Loading editor…'}
        </div>
      )}
      {phase === 'ready' && (enabled || rejected) && (
        <div className={styles.problems} aria-label="Document diagnostics" role="group">
          <span role="status">
            {rejected ? 'Schema unavailable: references must stay inside the document. ' : ''}
            {problemCount > 0 && problems
              ? `${problems.errors} ${problems.errors === 1 ? 'error' : 'errors'}, ${problems.warnings} ${problems.warnings === 1 ? 'warning' : 'warnings'}`
              : 'No problems reported'}
          </span>
          {problemCount > 0 && problems && <Button size="compact" variant="ghost" onClick={problems.goToFirst}>Go to problem</Button>}
        </div>
      )}
    </div>
  );
}

/** A lazily loaded source editor. Share its workspace with a mounted comparison or form to switch views without losing undo. */
export function CodeEditor(props: CodeEditorProps) {
  const workspace = useContext(EditorWorkspaceContext);
  return workspace ? <SourceSurface input={props} /> : (
    <EditorWorkspace view="source" views={sourceView} onViewChange={() => undefined} identity={props.accessibleLabel}>
      <SourceSurface input={props} />
    </EditorWorkspace>
  );
}
