import { KeyValue, Text, ValueChange } from '@omniviewdev/kit';
import styles from './ValueChange.examples.module.css';

/** A version in an update: the old one muted, the new one in the plain text colour. */
export const Default = () => <ValueChange from="0.36.0" to="0.37.0" />;

/** In a heading it takes the size and the weight of the heading, and the old value stays light. */
export const InHeading = () => (
  <Text as="h3" variant="heading">
    Omniview <ValueChange from="0.36.0" to="0.37.0" />
  </Text>
);

/** Rows of a review: the arrows stand on the line of the words, and a value that did not move is drawn alone. */
export const InRows = () => (
  <KeyValue
    labelWidth={96}
    rows={[
      { label: 'Chart', value: <ValueChange from="19.1.2" to="19.2.0" /> },
      { label: 'Replicas', value: <ValueChange from="2" to="3" /> },
      { label: 'Timeout', value: <ValueChange from="30s" to="30s" /> },
    ]}
  />
);

/** Identifiers in the code face. */
export const Mono = () => <ValueChange mono from="sha-8b8dd1f" to="sha-fa1c6a2" />;

/** A narrow box: the old value gives way first. */
export const Narrow = () => (
  <div className={styles.narrow}>
    <ValueChange from="registry.example/catalog:1.24.0" to="1.25.0" />
  </div>
);
