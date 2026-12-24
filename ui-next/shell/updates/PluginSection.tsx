import { Button, Notice, Text } from '@omniviewdev/kit';
import type { Updates, UpdatesSnapshot } from './store';
import type { PluginUpdate } from './types';
import styles from './UpdatesDialog.module.css';

// The plugins' part of the Software update dialog. It is a chunk of its own: most windows never open the dialog with a plugin to say something of.

export default function PluginSection({ updates, snapshot, onReview }: { readonly updates: Updates; readonly snapshot: UpdatesSnapshot; readonly onReview: (update: PluginUpdate) => void }) {
  const { available, applied, blocked } = snapshot.plugins;
  const { updating } = snapshot;
  const failed = [...snapshot.plugins.failed, ...snapshot.refused];
  if (available.length + applied.length + failed.length + blocked.length === 0) {
    return null;
  }

  return (
    <section className={styles.section} aria-label="Plugins">
      <Text as="h3" variant="title">Plugins</Text>
      {available.length === 0 ? null : (
        <ul className={styles.rows}>
          {available.map((item) => (
            <li key={item.pluginID}>
              <Text>{`${item.name}  ${item.installedVersion} → ${item.version}`}</Text>
              <Button size="row" description={item.name} disabledReason={updating ? 'The plugins are being updated.' : undefined} onClick={() => {
                onReview(item);
              }}>Review update</Button>
            </li>
          ))}
        </ul>
      )}
      {available.length < 2 && !updating ? null : (
        <>
          <Text as="p" tone="muted">Omniview downloads and checks each package before it replaces the installed one. A plugin may run code: update only plugins you trust.</Text>
          <Button icon="download" busy={updating} onClick={() => {
            void updates.updateAll();
          }}>{updating ? 'Updating plugins…' : `Update ${available.length} plugins`}</Button>
        </>
      )}
      {applied.length === 0 ? null : (
        <>
          <Text tone="muted">Updated automatically</Text>
          <ul className={styles.rows}>
            {applied.map((item) => <li key={item.pluginID}><Text>{`${item.name}  ${item.fromVersion} → ${item.version}`}</Text></li>)}
          </ul>
        </>
      )}
      {failed.map((item) => <Notice key={item.pluginID} tone="error" title={`${item.name} was not updated.`}>{item.message}</Notice>)}
      {blocked.length === 0 ? null : (
        <ul className={styles.rows}>
          {/* A plugin can have two: a release it cannot install, and a withdrawn installed version. */}
          {blocked.map((item) => <li key={`${item.pluginID}:${item.message}`}><Text tone="muted">{`${item.name}: ${item.message}`}</Text></li>)}
        </ul>
      )}
    </section>
  );
}
