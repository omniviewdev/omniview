import { FieldPath, Stack, Text } from '@omniviewdev/kit';
import styles from './FieldPath.examples.module.css';

const PATHS = [
  'spec.template.metadata.annotations[tools.example.io/restartedAt]',
  'spec.template.spec.containers[grafana].resources.limits.memory',
  'spec.template.metadata.annotations[checksum/secret]',
  'spec.replicas',
  'data[admin-password]',
];

const SHORT = ['spec.replicas', 'data[admin-password]', 'metadata.labels[app]', 'spec.paused'];

/** Whole, where there is room: containers quiet, keys as strings, the leaf strong. */
export const Whole = () => (
  <Stack gap={4}>
    {SHORT.map((path) => (
      <FieldPath key={path} path={path} />
    ))}
  </Stack>
);

/** Other paths are counted; the tip lists every one. */
export const WithMore = () => (
  <FieldPath
    path="webhooks[prometheusrulemutate.monitoring.coreos.com].clientConfig.caBundle"
    more={['webhooks[alertmanagerconfigsvalidate.monitoring.coreos.com].clientConfig.caBundle']}
  />
);

/** Short of room: containers give way first, then the key's domain, then the end of the key. The leaf is whole. */
export const ShortOfRoom = () => (
  <Stack gap={4}>
    {[320, 200, 130].map((width) => (
      <div key={width} className={styles.room} data-width={width}>
        {PATHS.map((path) => (
          <FieldPath key={path} path={path} />
        ))}
      </div>
    ))}
  </Stack>
);

/** In a sentence it stands on the line's baseline. */
export const InText = () => (
  <Text>
    Changed <FieldPath path="spec.template.spec.containers[grafana].image" /> an hour ago
  </Text>
);
