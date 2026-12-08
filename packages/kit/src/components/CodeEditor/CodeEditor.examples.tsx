import { useState } from 'react';
import { CodeEditor, type CodeEditorMarker } from '@omniviewdev/kit';
import styles from './Editor.examples.module.css';

const source = 'name: order-processor\nreplicas: two\n';
const schema = {
  type: 'object',
  properties: {
    name: { type: 'string', description: 'Name of the service.' },
    replicas: { type: 'integer', minimum: 1, description: 'Number of copies to run.' },
    state: { enum: ['active', 'paused'], description: 'Run or pause the service.' },
  },
};

/** An editable YAML document with local validation, hover and completion. The replicas field starts with a type error. */
export const EditableYaml = () => {
  const [value, setValue] = useState(source);
  return (
    <div className={styles.example}>
      <CodeEditor uri="service.yaml" accessibleLabel="Edit service configuration" language="yaml" value={value} onChange={setValue} schema={schema} />
    </div>
  );
};

/** Read-only JSON still supports Find and Symbols, but not Replace. */
export const ReadOnlyJson = () => (
  <div className={styles.example}>
    <CodeEditor uri="service.json" accessibleLabel="Read service configuration" language="json"
      value={'{\n  "name": "order-processor",\n  "replicas": 2\n}'} readOnly />
  </div>
);

/**
 * Plain text that a caller checks when the person asks to run it (Command or Control and Enter calls `onRun`): a problem it found is a marker at a place in the text, drawn there and listed in the problem navigator. Typing clears it, because it described the text as it was.
 * Columns are one-based and count UTF-16 code units.
 */
export const RunnableText = () => {
  const [value, setValue] = useState('MATCH (n) RETURN ¤');
  const [markers, setMarkers] = useState<readonly CodeEditorMarker[]>([]);
  return (
    <div className={styles.example}>
      <CodeEditor
        uri="statement.txt"
        accessibleLabel="Write a statement"
        language="text"
        value={value}
        onChange={(next) => {
          setValue(next);
          setMarkers([]);
        }}
        markers={markers}
        onRun={() => {
          const at = value.indexOf('¤');
          setMarkers(at < 0 ? [] : [{ startLineNumber: 1, startColumn: at + 1, severity: 'error', message: 'This character is not part of the language.' }]);
        }}
      />
    </div>
  );
};

const longStatement = 'MATCH (a:`widgets`)-[r:`owns`]-(b:`sprockets`) WHERE a.name STARTS WITH \'checkout\' AND b.labels.`app` IS NOT NULL RETURN a.name AS resource, type(r) AS relationship, b.kind AS kind, b.name AS other LIMIT 50';

/** Plain text whose long lines wrap to the width of the editor instead of scrolling sideways: `wrap` is where the editor starts, and the Wrap command of its toolbar still switches it. A line and a column stay those of the text, so a marker sits under the same character wrapped or not. */
export const WrappedText = () => {
  const [value, setValue] = useState(longStatement);
  return (
    <div className={styles.example}>
      <CodeEditor uri="long-statement.txt" accessibleLabel="Write a statement" language="text" value={value} onChange={setValue} wrap />
    </div>
  );
};
