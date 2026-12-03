import { DiffEditor } from '@omniviewdev/kit';
import styles from '../CodeEditor/Editor.examples.module.css';

const original = 'name: order-processor\nreplicas: 2\n';
const modified = 'name: order-processor\nreplicas: 3\nstate: active\n';

/** A read-only comparison of two YAML revisions. More can switch to inline view. */
export const Split = () => (
  <div className={styles.example}>
    <DiffEditor uri="service-revisions.yaml" language="yaml" accessibleLabel="Service configuration revisions" original={original} modified={modified} />
  </div>
);

/** A read-only comparison in one column. */
export const Inline = () => (
  <div className={styles.example}>
    <DiffEditor uri="service-review.yaml" language="yaml" accessibleLabel="Review service configuration" original={original} modified={modified} layout="inline" />
  </div>
);
