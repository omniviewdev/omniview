import { useState } from 'react';
import { CodeEditor } from '@omniviewdev/kit';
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
