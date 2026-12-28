import { useContext } from 'react';
import {
  EditorWorkspace,
  EditorWorkspaceContext,
  type EditorViewOption,
} from '../EditorWorkspace/EditorWorkspace';
import { useVisualSource } from '../ResourceGlyph/ResourceGlyph';
import type { CodeEditorProps } from './editorState';
import { EditorPlaceholder } from './EditorStatus';
import { glyphNodeOf } from './glyphNode';
import { loadRuntime, useEditorSurface } from './useEditorSurface';
import styles from './Editor.module.css';

const sourceView: readonly EditorViewOption[] = [{ value: 'source', label: 'Source' }];

function SourceSurface({ input: props }: { readonly input: CodeEditorProps }) {
  const visuals = useVisualSource();
  const { container, phase } = useEditorSurface(
    'source',
    props,
    (runtime, node, scope, notify) =>
      runtime.createSource(node, scope, notify, glyphNodeOf(visuals)),
    props.autoFocus,
  );
  const entry = props.autoFocus === true && phase !== 'error';
  const writable = props.onChange !== undefined && !props.readOnly && phase !== 'error';
  return (
    <div className={styles.surface}>
      <div
        ref={container}
        className={styles.viewport}
        aria-busy={phase === 'loading'}
        tabIndex={entry || writable ? -1 : undefined}
        data-page-entry={entry ? '' : undefined}
        data-ov-editor-input=""
        data-ov-selectable=""
      />
      <EditorPlaceholder phase={phase} kind="editor" />
    </div>
  );
}

/**
 * A lazily loaded source editor. Share its workspace with a mounted comparison or form to switch views without losing undo.
 * @category Editors
 */
export const CodeEditor = /* @__PURE__ */ Object.assign(
  function CodeEditor(props: CodeEditorProps) {
    const workspace = useContext(EditorWorkspaceContext);
    return workspace ? (
      <SourceSurface input={props} />
    ) : (
      <EditorWorkspace
        view="source"
        views={sourceView}
        onViewChange={() => undefined}
        identity={props.accessibleLabel}
      >
        <SourceSurface input={props} />
      </EditorWorkspace>
    );
  },
  {
    /**
     * Warm the window's shared scripts, styles and theme without starting workers or opening a document.
     * Call during idle time on a likely editing route, not at plugin registration. Optional; handle rejection.
     * Opening an editor shares the same in-flight load.
     */
    async preload(): Promise<void> {
      const { primeFont } = await loadRuntime();
      await primeFont();
    },
    /** Lets a plugin detect presentation support when the running host supplied this component. */
    supportsPresentation: true as const,
    /** Lets a plugin detect that the running host knows `suggestions="chosen"`. An older one ignores it: it marks the first row, and Enter writes it. */
    supportsChosenSuggestions: true as const,
  },
);
