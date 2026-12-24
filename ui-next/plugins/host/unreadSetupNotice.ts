import type { NoticesStore } from '../../shell';
import { DATA_SOURCES_ROUTE } from '../../shell/data-sources-page';

// The notice of a setup that this version does not read. The host answers each built-in that has one a single time (`PluginManager.TakeUnreadSetups`), so what is taken is shown at once; the record keeps it, with its way to the page that
// sets it up again.

export async function tellUnreadSetups(take: () => Promise<readonly string[]>, notices: Pick<NoticesStore, 'notify'>): Promise<void> {
  try {
    for (const name of await take()) {
      notices.notify({
        title: `${name} needs to be set up again`,
        detail: 'Connections saved by an earlier version are not read. Add them again.',
        severity: 'warning',
        initiator: 'system',
        key: `unread-setup/${name}`,
        actions: [{ label: 'Data sources', primary: true, route: DATA_SOURCES_ROUTE }],
      });
    }
  } catch (error) {
    console.warn('[setup] the earlier setups were not read', error);
  }
}
