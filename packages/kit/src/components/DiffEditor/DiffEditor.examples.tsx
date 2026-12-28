import { DiffEditor } from '@omniviewdev/kit';
import { ExampleStage } from '../../shared/ExampleStage';
import styles from '../CodeEditor/Editor.examples.module.css';

const original = 'name: order-processor\nreplicas: 2\n';
const modified = 'name: order-processor\nreplicas: 3\nstate: active\n';

/** A read-only comparison of two YAML revisions. More can switch to inline view. */
export const Split = () => (
  <ExampleStage boxClass={styles.example}>
    <DiffEditor
      uri="service-revisions.yaml"
      language="yaml"
      accessibleLabel="Service configuration revisions"
      original={original}
      modified={modified}
    />
  </ExampleStage>
);

/** A read-only comparison in one column. */
export const Inline = () => (
  <ExampleStage boxClass={styles.example}>
    <DiffEditor
      uri="service-review.yaml"
      language="yaml"
      accessibleLabel="Review service configuration"
      original={original}
      modified={modified}
      layout="inline"
    />
  </ExampleStage>
);
