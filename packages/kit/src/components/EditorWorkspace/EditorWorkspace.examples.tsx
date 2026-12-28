import { useState } from 'react';
import {
  CodeEditor,
  DiffEditor,
  EditorWorkspace,
  type EditorView,
  type EditorViewOption,
} from '@omniviewdev/kit';
import { ExampleStage } from '../../shared/ExampleStage';
import styles from '../CodeEditor/Editor.examples.module.css';

const baseline = 'name: order-processor\nreplicas: 2\n';
const views: readonly EditorViewOption[] = [
  { value: 'source', label: 'YAML' },
  { value: 'review', label: 'Review changes' },
];

/** One toolbar and one writable draft. Edits in the source and review views use the same undo history. */
export const EditableReview = () => {
  const [view, setView] = useState<EditorView>('source');
  const [value, setValue] = useState('name: order-processor\nreplicas: 3\n');
  return (
    <ExampleStage boxClass={styles.example}>
      <EditorWorkspace view={view} views={views} onViewChange={setView} identity="order-processor">
        <div className={styles.view} hidden={view !== 'source'}>
          <CodeEditor
            uri="service.yaml"
            language="yaml"
            value={value}
            onChange={setValue}
            accessibleLabel="Edit service configuration"
          />
        </div>
        {view === 'review' && (
          <DiffEditor
            uri="service.yaml"
            language="yaml"
            original={baseline}
            modified={value}
            onChange={setValue}
            accessibleLabel="Review service configuration"
          />
        )}
      </EditorWorkspace>
    </ExampleStage>
  );
};
