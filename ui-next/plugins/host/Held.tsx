import { EmptyState, PageHeader, ViewFrame } from '@omniviewdev/kit';
import { useReportSettled } from '../../shell';
import type { ConnectionsStore } from './connections/store';
import type { HostConnection } from './connections/types';
import { SelectionCleared } from './pageSelection';
import { PlaceholderPage } from './PlaceholderPage';

/** What the host says in the place of a page of a held connection (`HeldPage`). A chunk of its own: most windows never draw it. */
export default function Held({ entry, store }: { readonly entry: HostConnection; readonly store: ConnectionsStore | undefined }) {
  useReportSettled(true);
  return (
    <>
      <SelectionCleared />
      {entry.state === 'connecting' ? <PlaceholderPage title={entry.name} state={{ kind: 'loading' }} /> : (
        <ViewFrame label={entry.name} header={<PageHeader title={entry.name} />}>
          <EmptyState icon="unplug" title="Disconnected" action={{ label: 'Connect', onSelect: () => {
            // A start never rejects: why it failed is what the connection then says, on the page.
            store?.connect(entry.plugin, entry.key).catch(() => undefined);
          } }} />
        </ViewFrame>
      )}
    </>
  );
}
